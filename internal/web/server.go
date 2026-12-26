// Package web serves the cinatlas site: one search box over the same movie,
// person, and filming-location lookups the CLI answers, plus an interactive
// globe of every filming pin.
package web

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dcadolph/cinatlas/internal/card"
	"github.com/dcadolph/cinatlas/internal/ddd"
	"github.com/dcadolph/cinatlas/internal/fitfind"
	"github.com/dcadolph/cinatlas/internal/game"
	"github.com/dcadolph/cinatlas/internal/httpcache"
	"github.com/dcadolph/cinatlas/internal/imdb"
	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/sin"
	"github.com/dcadolph/cinatlas/internal/standins"
	"github.com/dcadolph/cinatlas/internal/taste"
	"github.com/dcadolph/cinatlas/internal/tmdb"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

//go:embed templates static
var siteFS embed.FS

// maxAlternates caps the other-matches strip under a result.
const maxAlternates = 5

// creditsPerPage sizes one filmography page.
const creditsPerPage = 24

// maxCast caps the cast shelf at top billing, where photos are dependable.
const maxCast = 14

// maxShelf caps each poster shelf on the home page.
const maxShelf = 12

// maxSimilar caps the more-like-this row on a movie page.
const maxSimilar = 6

// maxPlaceMovies caps the filmed-here shelf on a place page.
const maxPlaceMovies = 24

// Server renders and serves the cinatlas site.
type Server struct {
	// tmdb answers movie and person lookups.
	tmdb *tmdb.HTTPClient
	// locator answers filming facts in both directions.
	locator locate.Atlas
	// triggers answers content trigger lookups for the fit page, nil when no
	// DoesTheDogDie key is configured; hard vetoes then report as unverified.
	triggers ddd.TriggerSource
	// finder runs the family fit pipeline.
	finder *fitfind.Finder
	// sin runs the adults-only discovery lens.
	sin *sin.Finder
	// tmpl holds the parsed page templates.
	tmpl *template.Template
	// assets maps each static file name to its content version.
	assets map[string]string
	// log receives request diagnostics.
	log *slog.Logger
	// pinsBudget is how long an actor globe waits for its pin lookups before
	// it answers with the pins found so far.
	pinsBudget time.Duration
	// failed remembers titles whose location lookup just failed.
	failed *memo[struct{}]
	// answers remembers each title's places, so a globe asked again does not
	// decode and mine every title anew, and a jammed source does not hold
	// every visit up.
	answers *memo[placeAnswer]
	// refreshMu guards refreshing.
	refreshMu sync.Mutex
	// refreshing marks the titles whose short answer is being looked up
	// again in the background.
	refreshing map[string]bool
	// titleLookups shares each title's place lookup among the globes asking
	// for it at once.
	titleLookups *flights[*locate.Located]
	// prompts picks the home page's daily prompts.
	prompts *promptBoard
	// explicitHand holds the IMDB ids of the titles kept off the general
	// pages by hand.
	explicitHand map[string]bool
	// stands holds the proven stand-ins, the only ones a page may call that.
	stands *standins.Set
	// shelves holds the home shelves the background build left.
	shelves *homeShelves
	// countries maps places to countries for the person prompt check, nil
	// until UseCountries sets it.
	countries CountryFinder
	// placeCounter counts a title's precise places for the more-like-this row,
	// nil to keep the order TMDB gives.
	placeCounter PlaceCounter
	// drops names the filming places the atlas left out of a title, nil to
	// leave every title's places as its sources give them.
	drops DropFinder
	// audit checks curated places each night, nil to check none.
	audit PlaceAudit
	// namesakes names the other places that share a place's name, nil to
	// name none.
	namesakes Namesaker
	// addresses gives places their own addresses, nil to give none.
	addresses PlaceAddresses
	// titleIDs tells which IMDB id a title goes by, nil to take each as given.
	titleIDs TitleKeeper
	// titlePlaces finds the places of a person's titles, nil to leave them out.
	titlePlaces TitlePlacer
	// directory lists the places the Places page shows, nil to list none.
	directory PlaceDirectory
	// near finds titles by where they were shot, nil to find none.
	near NearFinder
	// placeCards holds the Places page's cards the background build left.
	placeCards *placeCards
	// pinGaps holds the pin films their place pages no longer list.
	pinGaps *pinGaps
	// wanted lists the titles crawlers were refused.
	wanted wantedTitles
	// pages keeps whole pages for crawlers and the sitemap, nil to keep none.
	pages *pageStore
	// room measures the volume the saved pages are on, nil when unknown.
	room RoomMeter
	// cards draws the pictures shared links show.
	cards *cardMaker
	// points finds where a place is, nil to draw places with no pin.
	points PlacePoints
	// nester groups a title's places, nil to list them flat.
	nester PlaceNester
	// game is the daily game.
	game *game.Game
	// lastVisit is the Unix time a person last asked for a page.
	lastVisit atomic.Int64
	// now returns the current time and is replaced in tests.
	now func() time.Time
}

// New returns a Server. It panics on nil required dependencies, which are
// developer errors, and returns an error only when the embedded templates fail
// to parse. A nil trigger source is allowed and disables content checks.
func New(client *tmdb.HTTPClient, locator locate.Atlas, triggers ddd.TriggerSource,
	log *slog.Logger) (*Server, error) {
	if client == nil {
		panic("web.New: tmdb client required")
	}
	if locator == nil {
		panic("web.New: locator required")
	}
	if log == nil {
		panic("web.New: logger required")
	}
	assets, err := assetVersions(siteFS)
	if err != nil {
		return nil, fmt.Errorf("web: %w", err)
	}
	tmpl, err := template.New("site").Funcs(template.FuncMap{
		"asset":     assetURL(assets),
		"shelf":     newShelf,
		"runtime":   formatRuntime,
		"rating":    formatRating,
		"shortDate": formatShortDate,
		"km":        model.FormatKM,
		"count":     model.FormatCount,
		"services":  eachService,
		"source":    sourceLabel,
		"add":       func(a, b int) int { return a + b },
		"sub":       func(a, b int) int { return a - b },
		"lacks":     client.Lacks,
		"person":    personPath,
		"joint":     joint,
		"yearOf":    yearOf,
	}).ParseFS(siteFS, "templates/*.html")
	if err != nil {
		return nil, fmt.Errorf("web: parse templates: %w", err)
	}
	pools, err := parsePromptPools(promptsTOML)
	if err != nil {
		return nil, fmt.Errorf("web: %w", err)
	}
	land, err := siteFS.ReadFile("static/land.svg")
	if err != nil {
		return nil, fmt.Errorf("web: %w", err)
	}
	painter, err := card.New(land)
	if err != nil {
		return nil, fmt.Errorf("web: %w", err)
	}
	stands := standins.Default()
	slots, subjects := provenSlots(pools.bySlot(), stands)
	prompts, err := newPromptBoard(slots, subjects, log)
	if err != nil {
		return nil, fmt.Errorf("web: %w", err)
	}
	return &Server{
		tmdb:         client,
		locator:      locator,
		triggers:     triggers,
		finder:       fitfind.New(client, triggers, log),
		sin:          sin.New(client, log),
		tmpl:         tmpl,
		assets:       assets,
		log:          log,
		pinsBudget:   pinsBudget,
		failed:       newMemo[struct{}](failMemoTTL),
		answers:      newMemo[placeAnswer](answerKeep),
		refreshing:   make(map[string]bool),
		titleLookups: newFlights[*locate.Located](pinsWorkTimeout),
		prompts:      prompts,
		explicitHand: pools.explicitTitles(),
		stands:       stands,
		pinGaps:      &pinGaps{},
		shelves:      newHomeShelves(),
		placeCards:   &placeCards{},
		cards:        newCardMaker(painter),
		game:         game.Default(),
		now:          time.Now,
	}, nil
}

// formatRuntime renders minutes as "1h 38m".
func formatRuntime(minutes int) string {
	if minutes < 60 {
		return fmt.Sprintf("%dm", minutes)
	}
	return fmt.Sprintf("%dh %dm", minutes/60, minutes%60)
}

// formatRating renders a 0 to 10 vote average with one decimal.
func formatRating(rating float64) string {
	return fmt.Sprintf("%.1f", rating)
}

// formatShortDate renders an ISO date as "Dec 19", falling back to the input.
func formatShortDate(iso string) string {
	t, err := time.Parse("2006-01-02", iso)
	if err != nil {
		return iso
	}
	return t.Format("Jan 2")
}

// Routes returns the site handler.
func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.handleHome)
	mux.HandleFunc("GET /search", s.handleSearch)
	mux.HandleFunc("GET /movie", s.handleMovie)
	mux.HandleFunc("GET /movie/{title}", s.handleMovie)
	mux.HandleFunc("GET /tv", s.handleShow)
	mux.HandleFunc("GET /tv/{title}", s.handleShow)
	mux.HandleFunc("GET /person", s.handlePerson)
	mux.HandleFunc("GET /people/{person}", s.handlePersonAddress)
	mux.HandleFunc("GET /place", s.handlePlace)
	mux.HandleFunc("GET /place/{place}", s.handlePlaceAddress)
	mux.HandleFunc("GET /place/films", s.handlePlaceFilms)
	mux.HandleFunc("GET /doubles", s.handleDoubles)
	mux.HandleFunc("GET /near", s.handleNear)
	mux.HandleFunc("POST /near/here", s.handleNearHere)
	mux.HandleFunc("GET /play", s.handlePlay)
	mux.HandleFunc("GET /play/day/{day}", s.handlePlayDay)
	mux.HandleFunc("GET /play/share/{day}", s.handlePlayShare)
	mux.HandleFunc("POST /play/guess", s.handlePlayGuess)
	mux.HandleFunc("GET /card/movie/{file}", s.handleTitleCard(s.tmdb.Movie))
	mux.HandleFunc("GET /card/tv/{file}", s.handleTitleCard(s.tmdb.Show))
	mux.HandleFunc("GET /card/place/{file}", s.handlePlaceCard)
	mux.HandleFunc("GET /card/play/{file}", s.handlePlayCard)
	mux.HandleFunc("GET /find", s.handleFind)
	mux.HandleFunc("GET /sin", s.handleSin)
	mux.HandleFunc("GET /sin/shelf", s.handleSinShelf)
	mux.HandleFunc("GET /globe", s.handleGlobe)
	mux.HandleFunc("GET /globe/pins", s.handleGlobePins)
	mux.HandleFunc("GET /fit", s.handleFit)
	mux.HandleFunc("GET /people/suggest", s.handlePeopleSuggest)
	mux.HandleFunc("GET /watch/panel", s.handleWatchPanel)
	mux.HandleFunc("GET /watch/badges", s.handleWatchBadges)
	mux.HandleFunc("GET /watch/services", s.handleWatchServices)
	mux.Handle("GET /static/", cacheStatic(s.assets, http.FileServerFS(siteFS)))
	mux.HandleFunc("GET /robots.txt", s.handleRobots)
	mux.HandleFunc("GET /sitemap.xml", s.handleSitemap)
	mux.HandleFunc("GET /sitemap/{file}", s.handleSitemapPart)
	mux.HandleFunc("/", s.handleNotFound)
	return compress(s.serveCrawlers(mux))
}

// handleNotFound renders a styled 404 for unknown paths.
func (s *Server) handleNotFound(w http.ResponseWriter, _ *http.Request) {
	s.render(w, http.StatusNotFound, "index.html", pageData{
		Error: "That reel does not exist. Try a search instead.",
	})
}

// pageData is everything one page render needs.
type pageData struct {
	// TryLater says the page could not be loaded now, nil on other pages.
	TryLater *tryLater
	// Query is the search text echoed back into the box.
	Query string
	// Movie is the movie result, nil on other pages.
	Movie *model.Movie
	// Person is the person result, nil on other pages.
	Person *model.Person
	// MovieAlternates are other search matches for disambiguation.
	MovieAlternates []model.Movie
	// PersonAlternates are other search matches for disambiguation.
	PersonAlternates []model.Person
	// MoreCast reports that the cast shelf was truncated to top billing.
	MoreCast bool
	// FullCreditsURL links the IMDB full cast page when the shelf truncates.
	FullCreditsURL string
	// PlayToday reports that the daily game has a day to play.
	PlayToday bool
	// Current is the home-page row of titles that are trending, in theaters,
	// or both, each once.
	Current []currentTitle
	// PopularPeople is the home-page people shelf: people whose globes meet
	// the person floor.
	PopularPeople []model.Person
	// Surprise is the home-page shelf of titles shot somewhere other than
	// where they are set.
	Surprise []model.Movie
	// Verdict answers where the title was filmed in one line.
	Verdict verdict
	// Coverage says how complete the page's answer is.
	Coverage coverage
	// Nearby links the richer places around a thin one.
	Nearby []wikidata.NearPlace
	// Places are the title's filming places, grouped by what holds them.
	Places []*placeGroup
	// WideOnly are the title's filming places when none is smaller than a
	// state, named in one line in place of a list and a map.
	WideOnly widePlaces
	// MapPins is the title's filming places as a JSON array for the map,
	// empty when none is a spot a map can pin.
	MapPins template.JS
	// Similar is the more-like-this row under a movie.
	Similar []model.Movie
	// Regions lists the countries the movie page can show availability for,
	// empty when the list could not be fetched.
	Regions []model.Region
	// Title is the page's own title, empty for the site's.
	Title string
	// Description is the one line that describes the page, empty for the
	// site's.
	Description string
	// Canonical is the page's one full address, empty when it has none.
	Canonical string
	// Card is the full address of the picture a shared link shows, empty for
	// a page with none of its own.
	Card string
	// Facts states what the page is about in the schema.org words search
	// engines read, empty when it states nothing.
	Facts template.JS
	// PlaceName is the place the doubles page answers for.
	PlaceName string
	// Place is the place a place page lists, nil on other pages.
	Place *placeView
	// PlacePrev and PlaceNext link the pages of a place's films around this
	// one, empty at either end.
	PlacePrev, PlaceNext string
	// Doubles are the proven stand-ins for the doubles page.
	Doubles []standins.Double
	// Fakes are the stand-ins that open the doubles page.
	Fakes []fake
	// Stands are the pairings no article confirms, for the doubles page.
	Stands []wikidata.Stand
	// Reverse reports that the doubles page is answering the flipped
	// question, which places stood in for the one named.
	Reverse bool
	// PlaceMovies are one page of films shot at the searched place.
	PlaceMovies []model.Movie
	// ContradictedNote heads the place's last titles, whose articles name other
	// places. It is empty when there are none.
	ContradictedNote string
	// ContradictedFrom is where in PlaceMovies those titles start, past its end
	// when they start on a later page.
	ContradictedFrom int
	// CountryOnly are the films whose only record at a country is the country
	// itself, listed apart from the rest.
	CountryOnly []model.Movie
	// PlaceTotal counts every film matched at the place.
	PlaceTotal int
	// PlacePicture is a photo of the place for its hero, nil when none fits.
	PlacePicture *wikidata.Picture
	// Page is the current place page, starting at 1.
	Page int
	// TotalPages counts the place pages.
	TotalPages int
	// Sort is the active place ordering.
	Sort string
	// Decade is the active decade filter, zero for all.
	Decade int
	// Decades lists the decades available to filter by.
	Decades []int
	// Media is the active medium filter on a person: movie, tv, or empty.
	Media string
	// Role is the active role filter on a person: acting, crew, or empty.
	Role string
	// Genre is the active genre filter on a person, empty for all.
	Genre string
	// Genres lists the genres available to filter a person's credits by.
	Genres []string
	// HasPlaces reports that some of the person's titles name a place, so they
	// can be filtered to those.
	HasPlaces bool
	// Placed is the active filter to titles with a recorded place.
	Placed bool
	// Work is one page of the person's titles.
	Work []workCard
	// PersonPlaces is where the person's titles were shot, nil when nothing can
	// be said of it.
	PersonPlaces *personPlaces
	// Filtered reports that some filter narrows a person's credits.
	Filtered bool
	// PersonPrev links the previous page of a person's credits with every filter
	// kept, empty on the first page.
	PersonPrev string
	// PersonNext links the next page of a person's credits with every filter kept,
	// empty on the last page.
	PersonNext string
	// PersonClear links the person's credits with every filter cleared.
	PersonClear string
	// SearchMovies are unified-search movie matches in relevance order.
	SearchMovies []model.Movie
	// SearchPeople are unified-search person matches in relevance order.
	SearchPeople []model.Person
	// FirstPeople are the listed people the People page links to.
	FirstPeople []listedPerson
	// NamedPeople are the people a search named outright, each with a row of
	// their films shown above the title matches.
	NamedPeople []personFilms
	// TitlesHeading names the title-match row when NamedPeople is set, so
	// titles that only mention a person sit clearly below their own work.
	TitlesHeading string
	// AtMovies are unified-search films shot at the query as a place.
	AtMovies []model.Movie
	// PlaceHit is the place AtMovies were shot at, nil when there is none.
	PlaceHit *placeHit
	// PlaceFirst reports that the place goes above the titles and people.
	PlaceFirst bool
	// PlaceNote answers for a name no film was shot at, nil when there is
	// nothing to say of it.
	PlaceNote *placeNote
	// SearchShows are unified-search series matches in relevance order.
	SearchShows []model.Movie
	// PeopleFirst orders the people shelf above movies when a person
	// outranked every movie.
	PeopleFirst bool
	// ShowsFirst orders the series shelf above movies when a series
	// outranked everything else.
	ShowsFirst bool
	// Corrected is the name of the top match a fuzzy fallback found, empty
	// when the original query found results directly.
	Corrected string
	// HomePins is the home globe's famous filming places as a JSON array, set
	// only on the home page.
	HomePins template.JS
	// HomePrompts are the day's example questions under the home intro.
	HomePrompts []homePrompt
	// Error is a human-readable failure to show instead of a result.
	Error string
}

// applyMulti fills the unified-search shelves from one blended search, each
// capped at a shelf's length, and ranks them for the query.
func (d *pageData) applyMulti(query string, m tmdb.Multi) {
	d.SearchMovies = m.Movies[:min(len(m.Movies), maxShelf)]
	d.SearchShows = m.Shows[:min(len(m.Shows), maxShelf)]
	d.SearchPeople = m.People[:min(len(m.People), maxShelf)]
	d.PeopleFirst = m.First == "person"
	d.ShowsFirst = m.First == model.MediaTV
	rankSearch(query, d)
}

// hasSearchResults reports whether any unified-search shelf has an entry.
func (d *pageData) hasSearchResults() bool {
	return len(d.SearchMovies) > 0 || len(d.SearchShows) > 0 ||
		len(d.SearchPeople) > 0 || len(d.AtMovies) > 0 || len(d.NamedPeople) > 0
}

// shelf is one titled row of posters, for templates that render films and
// series alike.
type shelf struct {
	// Heading names the row, such as Movies or Series.
	Heading string
	// Titles are the posters in order.
	Titles []model.Movie
}

// newShelf builds a shelf for a template call.
func newShelf(heading string, titles []model.Movie) shelf {
	return shelf{Heading: heading, Titles: titles}
}

// handleSearch renders one query across every axis at once: movies, people,
// and the query as a filming place, most relevant first.
func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	ctx, failures := watchSlips(r.Context())
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	data := pageData{Query: query}
	if query == "" {
		data.Error = "Type a film, a name, or a place."
		s.render(w, http.StatusNotFound, "index.html", data)
		return
	}
	if s.answerQuestion(w, r, query) {
		return
	}

	var wg sync.WaitGroup
	wg.Go(func() {
		multi, err := s.tmdb.SearchMulti(ctx, query)
		if err != nil {
			s.log.Error("multi search failed", "query", query, "err", err)
			slipped(ctx, err)
			return
		}
		data.applyMulti(query, multi)
	})
	wg.Go(func() { data.PlaceHit, data.AtMovies = s.searchPlace(ctx, query) })
	wg.Wait()

	if data.PlaceHit == nil {
		data.PlaceNote = s.searchNote(ctx, query, &data)
	}
	data.PlaceFirst = placeLeads(query, &data)
	if !data.hasSearchResults() && (data.PlaceNote == nil || data.PlaceNote.Near == nil) {
		s.correctSearch(ctx, query, &data)
	}
	if data.Corrected == "" {
		s.attachPersonFilms(ctx, query, data.PeopleFirst, &data)
	}
	s.tellApart(ctx, data.SearchMovies, data.AtMovies)
	failure := failures.Err()
	if failure != nil {
		w.Header().Set("Cache-Control", "no-store")
	}
	if !data.hasSearchResults() && data.PlaceNote == nil {
		if failure != nil {
			s.renderTryLater(w, r, data, laterSearch, failure)
			return
		}
		data.Error = fmt.Sprintf("We could not find a film, a person, or a place called %q.", query)
		s.render(w, http.StatusNotFound, "index.html", data)
		return
	}
	s.render(w, http.StatusOK, "index.html", data)
}

// correctSearch answers a search that found nothing as typed: with the films
// of the place it nearly names, with the titles and people nearly named, or
// with both when each is close.
func (s *Server) correctSearch(ctx context.Context, query string, data *pageData) {
	var similar []wikidata.Address
	if data.PlaceNote != nil {
		similar = data.PlaceNote.Similar
	}
	s.fuzzyFallback(ctx, query, data)
	if len(similar) == 0 {
		return
	}
	if nameScore(query, data.Corrected) < titleTypoScore {
		*data = pageData{Query: data.Query, PlaceNote: data.PlaceNote}
	}
	result, err := s.locator.At(ctx, similar[0].Item, locate.AtQuery{Limit: maxSimilar})
	if err != nil {
		s.log.Error("place search failed", "place", similar[0].Name, "err", err)
		slipped(ctx, err)
		return
	}
	if len(result.Movies) > 0 {
		data.PlaceHit, data.AtMovies = addressHit(similar[0]), result.Movies
		data.PlaceFirst = mostVoted(data) < wellKnownVotes
	}
}

// fuzzyFallback retries the multi search with typo-tolerant variants of the
// query and fills data with the first variant that matches, recording it as
// the correction. When no variant matches a title, it falls back to a
// similarity-ranked person lookup so a badly misspelled name still resolves.
// It is a no-op when nothing plausible is found.
func (s *Server) fuzzyFallback(ctx context.Context, query string, data *pageData) {
	for _, variant := range relaxQuery(query) {
		multi, err := s.tmdb.SearchMulti(ctx, variant)
		if err != nil {
			s.log.Error("fuzzy search failed", "variant", variant, "err", err)
			slipped(ctx, err)
			continue
		}
		if len(multi.Movies) == 0 && len(multi.Shows) == 0 && len(multi.People) == 0 {
			continue
		}
		data.applyMulti(query, multi)
		data.Corrected = topName(multi)
		return
	}

	people := s.fuzzyPeople(ctx, query)
	if len(people) == 0 {
		return
	}
	data.SearchPeople = people[:min(len(people), maxShelf)]
	data.PeopleFirst = true
	data.Corrected = people[0].Name
}

// topName returns the name of a blended search's most relevant match, so a
// correction shows the title the reader meant rather than the trimmed words
// that found it. It returns "" when the search matched nothing.
func topName(m tmdb.Multi) string {
	switch {
	case m.First == "person" && len(m.People) > 0:
		return m.People[0].Name
	case m.First == model.MediaTV && len(m.Shows) > 0:
		return m.Shows[0].Title
	case len(m.Movies) > 0:
		return m.Movies[0].Title
	case len(m.Shows) > 0:
		return m.Shows[0].Title
	case len(m.People) > 0:
		return m.People[0].Name
	}
	return ""
}

// fuzzyPeople resolves a misspelled name to real people by searching TMDB for
// the query, each of its words, and the prefix-relaxed variants, then ranking
// every distinct candidate by name similarity to the query. It returns the
// matches above the plausibility threshold, best first, or nil when none clear
// it. This is what turns "matthew mcaughnehey" into Matthew McConaughey: the
// bare query returns nothing, but the "matthew" word search surfaces him and
// the last name still scores closest.
func (s *Server) fuzzyPeople(ctx context.Context, query string) []model.Person {
	seen := make(map[int]bool)
	var candidates []model.Person
	for _, variant := range personSearchVariants(query) {
		results, err := s.tmdb.SearchPerson(ctx, variant)
		if err != nil {
			s.log.Error("fuzzy person search failed", "variant", variant, "err", err)
			slipped(ctx, err)
			continue
		}
		for _, p := range results {
			if !seen[p.TMDBID] {
				seen[p.TMDBID] = true
				candidates = append(candidates, p)
			}
		}
		if len(candidates) >= 60 {
			break
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		return nameScore(query, candidates[i].Name) > nameScore(query, candidates[j].Name)
	})
	var matches []model.Person
	for _, p := range candidates {
		if nameScore(query, p.Name) < nameMatchThreshold {
			break
		}
		matches = append(matches, p)
	}
	return matches
}

// handleHome renders the search page: the globe of famous filming places, the
// day's game, and the shelves the background build left. Nothing unreleased is
// shown, and no title is checked while the visitor waits.
func (s *Server) handleHome(w http.ResponseWriter, _ *http.Request) {
	pins, err := homePinsJS(time.Now(), s.pinGaps)
	if err != nil {
		s.log.Error("home pins failed", "err", err)
	}
	data := pageData{HomePins: pins, HomePrompts: s.prompts.today(time.Now())}
	_, data.PlayToday = s.openDay(game.DayAt(s.now().UTC()))
	s.shelves.fill(&data)
	s.render(w, http.StatusOK, "index.html", data)
}

// pastReleases keeps, in order, the titles whose release date has come by
// now's date, capped at limit. A title with no date is left out, since it
// cannot be shown to be out. ISO dates compare correctly as strings.
func pastReleases(movies []model.Movie, now time.Time, limit int) []model.Movie {
	today := now.Format("2006-01-02")
	out := make([]model.Movie, 0, min(len(movies), limit))
	for _, m := range movies {
		if len(out) == limit {
			break
		}
		if m.ReleaseDate != "" && m.ReleaseDate <= today {
			out = append(out, m)
		}
	}
	return out
}

// handleMovie resolves a movie by id or query and renders its full card:
// details, top-billed cast, filming locations with a map, and similar titles.
func (s *Server) handleMovie(w http.ResponseWriter, r *http.Request) {
	s.handleTitle(w, r, "")
}

// handleShow resolves a series by id or query and renders the same card a
// movie gets, with the series facts in place of the film ones.
func (s *Server) handleShow(w http.ResponseWriter, r *http.Request) {
	s.handleTitle(w, r, model.MediaTV)
}

// handleTitle renders the card for a film or, for model.MediaTV, a series.
func (s *Server) handleTitle(w http.ResponseWriter, r *http.Request, media string) {
	ctx := r.Context()
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	data := pageData{Query: query}

	fetch, similar, resolve := s.tmdb.Movie, s.tmdb.Recommendations, s.resolveMovieID
	if media == model.MediaTV {
		fetch, similar, resolve = s.tmdb.Show, s.tmdb.ShowRecommendations, s.resolveShowID
	}
	var id int
	var err error
	if imdbID := strings.TrimSpace(r.URL.Query().Get("imdb")); imdbID != "" {
		// An IMDB id is what Wikidata records, so links from the doubles page
		// carry one. It can name a series as well as a film. The redirect is
		// temporary because TMDB can remap ids.
		if s.titleIDs != nil {
			imdbID = s.titleIDs.KeptID(imdbID)
		}
		found, err := s.findIMDB(ctx, imdbID, &data)
		switch {
		case err != nil:
			s.renderTryLater(w, r, data, laterTitle, err)
		case found == nil:
			s.render(w, http.StatusNotFound, "index.html", data)
		default:
			http.Redirect(w, r, found.Path(), http.StatusFound)
		}
		return
	}
	id, err = resolve(ctx, r, &data)
	if err != nil {
		s.renderTryLater(w, r, data, laterMedia(media), err)
		return
	}
	if id == 0 {
		s.render(w, http.StatusNotFound, "index.html", data)
		return
	}
	title, old, err := orStored(ctx, func(ctx context.Context) (*model.Movie, error) { return fetch(ctx, id) })
	if errors.Is(err, tmdb.ErrNotFound) {
		data.Error = "That title is not in the database."
		s.render(w, http.StatusNotFound, "index.html", data)
		return
	}
	if err != nil {
		s.log.Error("title fetch failed", "media", media, "id", id, "err", err)
		s.renderTryLater(w, r, data, laterMedia(media), err)
		return
	}
	// A title drawn from an old answer means TMDB is out of reach, so the rest
	// of its facts come from what is stored too instead of waiting on it.
	tmdbCtx := ctx
	if old {
		s.log.Warn("title drawn from an old answer", "media", media, "id", id)
		tmdbCtx, _ = httpcache.StoredOnly(ctx)
	}
	// A search that landed here keeps its address, so its other matches show.
	if path := title.Path(); titleID(r) != "" && r.URL.Path != path {
		w.Header().Set("Cache-Control", staticMaxAge)
		http.Redirect(w, r, path, http.StatusMovedPermanently)
		return
	}
	partial := s.attachPlaces(ctx, title)
	if len(title.Cast) > maxCast {
		title.Cast = title.Cast[:maxCast]
		data.MoreCast = true
		data.FullCreditsURL = imdb.FullCreditsURL(title.IMDBID)
	}
	if data.Query == "" {
		data.Query = title.Title
	}
	flat := make(chan bool, 1)
	go func() { flat <- s.nestPlaces(ctx, title) }()
	unsorted := false
	if recs, err := similar(tmdbCtx, title.TMDBID); err != nil {
		s.log.Error("recommendations fetch failed", "media", media, "id", title.TMDBID, "err", err)
	} else {
		data.Similar, unsorted = s.mappedFirst(ctx, recs)
	}
	if regions, err := s.tmdb.WatchRegions(tmdbCtx); err != nil {
		s.log.Error("watch regions fetch failed", "err", err)
	} else {
		data.Regions = regions
	}
	partial = <-flat || partial || unsorted
	// A page drawn from an old answer, or missing streaming facts or places a
	// failed source left out, is never stored, so the next visit can fill them
	// in.
	if old || title.WatchUnknown || partial {
		w.Header().Set("Cache-Control", "no-store")
	}
	data.Movie = title
	title.Locations = leadFirst(title)
	data.Verdict = titleVerdict(title)
	if data.WideOnly = wideOnly(title.Locations); len(data.WideOnly) == 0 && !onlyPaidFor(title.Locations) {
		data.Places = groupPlaces(title.Locations)
	}
	data.Coverage = titleCoverage(title)
	if pins := moviePins(title); len(pins) > 0 {
		data.MapPins = s.pinsJS(pins)
	}
	data.Title = "Where was " + title.Title + " filmed?"
	data.Description = titleDescription(title)
	data.Canonical = siteURL + title.Path()
	data.Card = cardURL(title.Path())
	data.Facts = s.factsJS(titleFacts(title))
	s.render(w, http.StatusOK, "index.html", data)
}

// attachPlaces fills filming and setting facts on the movie, best effort. Its
// stand-ins are the proven ones, which need no source to answer. It reports whether a failed source may have left the places short.
func (s *Server) attachPlaces(ctx context.Context, movie *model.Movie) bool {
	if movie.IMDBID == "" {
		return false
	}
	defer s.stands.Attach(movie)
	located, err := s.locateTitle(ctx, movie.IMDBID, movie.Genres)
	if err != nil {
		s.log.Error("location lookup failed", "imdbId", movie.IMDBID, "err", err)
		return true
	}
	movie.SetIn = located.SetIn
	if located.Item != "" {
		movie.WikidataURL = "https://www.wikidata.org/wiki/" + located.Item + "#P915"
	}
	movie.Animated = animated(movie.Genres, located)
	movie.Locations = located.Filming
	if len(located.Unconfirmed) > 0 {
		movie.Locations = slices.Clone(located.Filming)
		for i := range movie.Locations {
			movie.Locations[i].Unconfirmed = slices.Contains(located.Unconfirmed, movie.Locations[i].Name)
		}
	}
	return located.Partial
}

// animated reports whether a title is drawn rather than shot, going by its
// genres, unless it is a documentary or its sources say it joins live action
// with animation. A filming place of a drawn title counts only when its
// article confirms it.
func animated(genres []string, located *locate.Located) bool {
	return slices.Contains(genres, "Animation") && !documentary(genres) && (located == nil || !located.Mixed)
}

// documentary reports whether a title's genres make it a documentary.
func documentary(genres []string) bool {
	return slices.Contains(genres, "Documentary")
}

// titleID returns the title id a request names, in its path ahead of the
// title's name or in the older id parameter, or "" when it names none.
func titleID(r *http.Request) string {
	if title := r.PathValue("title"); title != "" {
		id, _, _ := strings.Cut(title, "-")
		return id
	}
	return r.URL.Query().Get("id")
}

// resolveShowID picks the series id from the address or the top search
// match, filling alternates and the error message as it goes. It returns 0 when
// there is none, and an error when TMDB could not be asked.
func (s *Server) resolveShowID(ctx context.Context, r *http.Request, data *pageData) (int, error) {
	if idStr := titleID(r); idStr != "" {
		id, err := strconv.Atoi(idStr)
		if err != nil || id <= 0 {
			data.Error = "That link looks malformed."
			return 0, nil
		}
		return id, nil
	}
	if data.Query == "" {
		data.Error = "Type a series title to look it up."
		return 0, nil
	}
	results, _, err := orStored(ctx, func(ctx context.Context) ([]model.Movie, error) {
		return s.tmdb.SearchShow(ctx, data.Query)
	})
	if err != nil {
		s.log.Error("series search failed", "query", data.Query, "err", err)
		return 0, err
	}
	if len(results) == 0 {
		data.Error = fmt.Sprintf("No series found for %q.", data.Query)
		return 0, nil
	}
	leadTies(data.Query, results)
	if len(results) > 1 {
		end := min(len(results), maxAlternates+1)
		data.MovieAlternates = results[1:end]
	}
	return results[0].TMDBID, nil
}

// findIMDB resolves an IMDB title id to the film or series TMDB files under
// it, setting the page error and returning nil when there is none. It returns
// an error when TMDB could not be asked.
func (s *Server) findIMDB(ctx context.Context, imdbID string, data *pageData) (*model.Movie, error) {
	found, _, err := orStored(ctx, func(ctx context.Context) (*model.Movie, error) {
		return s.tmdb.FindByIMDB(ctx, imdbID)
	})
	if errors.Is(err, tmdb.ErrNotFound) || err == nil && found == nil {
		data.Error = "That film is not in the database under that id."
		return nil, nil
	}
	if err != nil {
		s.log.Error("imdb lookup failed", "imdb", imdbID, "err", err)
		return nil, err
	}
	return found, nil
}

// resolveMovieID picks the movie id from the address or the top search
// match, filling alternates and the error message as it goes. It returns 0 when
// there is none, and an error when TMDB could not be asked.
func (s *Server) resolveMovieID(ctx context.Context, r *http.Request, data *pageData) (int, error) {
	if idStr := titleID(r); idStr != "" {
		id, err := strconv.Atoi(idStr)
		if err != nil || id <= 0 {
			data.Error = "That link looks malformed."
			return 0, nil
		}
		return id, nil
	}
	if data.Query == "" {
		data.Error = "Type a movie title to look it up."
		return 0, nil
	}
	results, _, err := orStored(ctx, func(ctx context.Context) ([]model.Movie, error) {
		return s.tmdb.SearchMovie(ctx, data.Query)
	})
	if err != nil {
		s.log.Error("movie search failed", "query", data.Query, "err", err)
		return 0, err
	}
	if len(results) == 0 {
		data.Error = fmt.Sprintf("No movie found for %q.", data.Query)
		return 0, nil
	}
	leadTies(data.Query, results)
	if len(results) > 1 {
		end := min(len(results), maxAlternates+1)
		data.MovieAlternates = results[1:end]
	}
	return results[0].TMDBID, nil
}

// handlePerson resolves a person by id or query and renders their card with a
// capped filmography.
// findData is everything the mood-search page needs.
type findData struct {
	// Query is the mood text echoed back into the box.
	Query string
	// Movies are the discovered films in ranked order.
	Movies []model.Movie
	// Chips describe how the query was read, for display.
	Chips []string
	// Searched reports that a query ran, distinguishing an empty box from a
	// query that found nothing.
	Searched bool
}

// maxFindResults caps the mood-search shelf.
const maxFindResults = 24

// handleFind answers a plain-language mood with discovered films. It reads the
// query into an intent with the lexicon
// is wired, resolves theme keywords to ids, and runs a TMDB discovery.
func (s *Server) handleFind(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	data := findData{Query: query}
	if query == "" {
		s.render(w, http.StatusOK, "find.html", data)
		return
	}
	data.Searched = true

	// Pull any named cast out first so the remainder reads as pure mood.
	ctx, failures := watchSlips(ctx)
	castIDs, castNames, mood := s.castFilter(ctx, query)
	if err := failures.Err(); err != nil {
		s.renderTryLater(w, r, pageData{Query: query}, laterSearch, err)
		return
	}

	intent := taste.Parse(mood)
	data.Chips = castChips(castNames, intent.Labels())

	movies, err := s.discover(ctx, intent, castIDs)
	if err != nil {
		s.log.Error("discover failed", "query", query, "err", err)
		s.render(w, http.StatusBadGateway, "find.html", data)
		return
	}
	if failures.Err() != nil {
		w.Header().Set("Cache-Control", "no-store")
	}
	data.Movies = movies[:min(len(movies), maxFindResults)]
	s.render(w, http.StatusOK, "find.html", data)
}

// minDiscoverResults is the shelf size discovery tries to reach before it
// relaxes filters.
const minDiscoverResults = 8

// discover runs a TMDB discovery for the intent and any named cast, relaxing
// from most specific to least until the shelf fills. Keywords drop first, then
// a blended genre set narrows to its lead genre. The cast filter and quality
// floors never relax, since those are hard constraints the viewer asked for.
func (s *Server) discover(ctx context.Context, intent taste.Intent, castIDs []int) ([]model.Movie, error) {
	base := tmdb.DiscoverQuery{
		WithGenres:     intent.Genres,
		WithoutGenres:  intent.ExcludeGenres,
		WithCast:       castIDs,
		VoteAverageGTE: intent.MinRating,
		VoteCountGTE:   intent.MinVotes,
		SortBy:         intent.Sort,
	}
	if intent.YearFrom > 0 {
		base.ReleaseDateGTE = fmt.Sprintf("%04d-01-01", intent.YearFrom)
	}
	if intent.YearTo > 0 {
		base.ReleaseDateLTE = fmt.Sprintf("%04d-12-31", intent.YearTo)
	}

	attempts := make([]tmdb.DiscoverQuery, 0, 3)
	if keywords := s.resolveKeywords(ctx, intent.Keywords); len(keywords) > 0 {
		withKeywords := base
		withKeywords.WithKeywords = keywords
		attempts = append(attempts, withKeywords)
	}
	attempts = append(attempts, base)
	if len(base.WithGenres) > 1 {
		primary := base
		primary.WithGenres = base.WithGenres[:1]
		attempts = append(attempts, primary)
	}

	var best []model.Movie
	for _, attempt := range attempts {
		movies, err := s.tmdb.Discover(ctx, attempt)
		if err != nil {
			return nil, err
		}
		if len(movies) >= minDiscoverResults {
			return movies, nil
		}
		if len(movies) > len(best) {
			best = movies
		}
	}
	return best, nil
}

// castTriggers are the words that introduce a named actor in a mood query.
var castTriggers = map[string]bool{
	"with": true, "starring": true, "featuring": true, "stars": true,
}

// nameStops end a candidate actor name inside a query.
var nameStops = map[string]bool{
	"in": true, "the": true, "cast": true, "and": true, "or": true,
	"a": true, "an": true, "as": true, "that": true, "who": true,
	"from": true, "to": true, "movie": true, "movies": true,
	"film": true, "films": true,
}

// castFilter extracts named cast members from a mood query, resolves each to a
// TMDB id, and returns the ids, their display names, and the query with those
// names removed so the remainder reads as pure mood.
func (s *Server) castFilter(ctx context.Context, query string) ([]int, []string, string) {
	words := strings.Fields(query)
	var ids []int
	var names []string
	kept := make([]string, 0, len(words))
	for i := 0; i < len(words); {
		if !castTriggers[strings.ToLower(words[i])] {
			kept = append(kept, words[i])
			i++
			continue
		}
		end := i + 1
		var candidate []string
		for end < len(words) && len(candidate) < 3 && !nameStops[strings.ToLower(words[end])] {
			candidate = append(candidate, words[end])
			end++
		}
		if id, name, ok := s.resolveActor(ctx, strings.Join(candidate, " ")); ok {
			ids = append(ids, id)
			names = append(names, name)
			i = end
			continue
		}
		kept = append(kept, words[i])
		i++
	}
	return ids, names, strings.Join(kept, " ")
}

// resolveActor resolves a candidate name to a TMDB person, requiring a close
// name match so a stray word is not mistaken for a star.
func (s *Server) resolveActor(ctx context.Context, name string) (int, string, bool) {
	if strings.TrimSpace(name) == "" {
		return 0, "", false
	}
	people := s.fuzzyPeople(ctx, name)
	if len(people) == 0 {
		return 0, "", false
	}
	return people[0].TMDBID, people[0].Name, true
}

// castChips prefixes the read chips with a "with <name>" chip per named actor.
func castChips(names, labels []string) []string {
	chips := make([]string, 0, len(names)+len(labels))
	for _, name := range names {
		chips = append(chips, "with "+name)
	}
	return append(chips, labels...)
}

// resolveKeywords maps each theme term to the ids of the TMDB keywords that say
// it, dropping terms that none does.
func (s *Server) resolveKeywords(ctx context.Context, terms []string) []int {
	var ids []int
	for _, term := range terms {
		matches, err := s.tmdb.Keyword(ctx, term)
		if err != nil {
			s.log.Error("keyword resolve failed", "term", term, "err", err)
			slipped(ctx, err)
			continue
		}
		ids = append(ids, tmdb.KeywordIDs(matches, term)...)
	}
	return ids
}

// handlePerson renders a person's page, found by id or by name. With neither
// given it shows the People page, which asks for a name.
func (s *Server) handlePerson(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	data := pageData{Query: query}
	if query == "" && r.URL.Query().Get("id") == "" {
		data.FirstPeople = rankedPeople()[:firstPeople]
		s.render(w, http.StatusOK, "people.html", data)
		return
	}

	id, err := s.resolvePersonID(ctx, r, &data)
	if err != nil {
		s.renderTryLater(w, r, data, laterSearch, err)
		return
	}
	if id == 0 {
		s.render(w, http.StatusNotFound, "index.html", data)
		return
	}
	if _, listed := listedPeople()[id]; listed && query == "" {
		w.Header().Set("Cache-Control", staticMaxAge)
		http.Redirect(w, r, personURL(id, personParams(r)), http.StatusMovedPermanently)
		return
	}
	s.renderPerson(w, r, id, data)
}

// renderPerson renders the page of the person with a TMDB id.
func (s *Server) renderPerson(w http.ResponseWriter, r *http.Request, id int, data pageData) {
	ctx := r.Context()
	person, old, err := orStored(ctx, func(ctx context.Context) (*model.Person, error) { return s.tmdb.Person(ctx, id) })
	if errors.Is(err, tmdb.ErrNotFound) {
		s.handleNotFound(w, r)
		return
	}
	if err != nil {
		s.log.Error("person fetch failed", "id", id, "err", err)
		s.renderTryLater(w, r, data, laterPerson, err)
		return
	}
	if old {
		s.log.Warn("person drawn from an old answer", "id", id)
		w.Header().Set("Cache-Control", "no-store")
	}
	if data.Query == "" {
		data.Query = person.Name
	}

	page := pageNumber(r.URL.Query().Get("page"))
	data.Sort = r.URL.Query().Get("sort")
	data.Decade, _ = strconv.Atoi(r.URL.Query().Get("decade"))
	data.Media = r.URL.Query().Get("media")
	data.Role = r.URL.Query().Get("role")
	data.Genre = r.URL.Query().Get("genre")
	data.Placed = r.URL.Query().Get("placed") == "1"
	s.describePerson(w, &data, person)
	// Filter options come from the full credit set so a choice never hides the
	// others.
	data.Decades = model.CreditDecades(person.Credits)
	data.Genres = model.CreditGenres(person.Credits)

	credits := model.FilterCreditsByMedia(person.Credits, data.Media)
	credits = model.FilterCreditsByRole(credits, data.Role)
	credits = model.FilterCreditsByGenre(credits, data.Genre)
	credits = model.FilterCreditsByDecade(credits, data.Decade)
	model.SortCredits(credits, data.Sort)
	work := s.workCards(credits)
	data.HasPlaces = data.Placed || slices.ContainsFunc(work, func(c workCard) bool { return c.Place != nil })
	if data.Placed {
		work = slices.DeleteFunc(work, func(c workCard) bool { return c.Place == nil })
	}
	total := len(work)
	data.Page = page
	data.TotalPages = (total + creditsPerPage - 1) / creditsPerPage
	data.Filtered = data.Decade != 0 || data.Media != "" || data.Role != "" || data.Genre != "" || data.Placed
	data.PersonClear = personURL(id, url.Values{"sort": {data.Sort}})
	filters := url.Values{
		"sort": {data.Sort}, "decade": {strconv.Itoa(data.Decade)},
		"media": {data.Media}, "role": {data.Role}, "genre": {data.Genre},
	}
	if data.Placed {
		filters.Set("placed", "1")
	}
	if page > 1 {
		filters.Set("page", strconv.Itoa(page-1))
		data.PersonPrev = personURL(id, filters)
	}
	if page < data.TotalPages {
		filters.Set("page", strconv.Itoa(page+1))
		data.PersonNext = personURL(id, filters)
	}
	start := (page - 1) * creditsPerPage
	if start < total {
		data.Work = work[start:min(total, start+creditsPerPage)]
	}
	data.Person = person
	s.render(w, http.StatusOK, "index.html", data)
}

// maxPage is the highest page number a list is asked for. No list comes near
// it, and it keeps the arithmetic on page numbers from overflowing.
const maxPage = 10_000

// pageNumber reads a page number, which is 1 when raw names none.
func pageNumber(raw string) int {
	page, err := strconv.Atoi(raw)
	if err != nil || page < 1 {
		return 1
	}
	return min(page, maxPage)
}

// resolvePersonID picks the person id from the id parameter or the top search
// match, filling alternates and the error message as it goes. It returns 0 when
// there is none, and an error when TMDB could not be asked.
func (s *Server) resolvePersonID(ctx context.Context, r *http.Request, data *pageData) (int, error) {
	if idStr := r.URL.Query().Get("id"); idStr != "" {
		id, err := strconv.Atoi(idStr)
		if err != nil || id <= 0 {
			data.Error = "That link looks malformed."
			return 0, nil
		}
		return id, nil
	}
	if data.Query == "" {
		data.Error = "Type a name to look it up."
		return 0, nil
	}
	results, _, err := orStored(ctx, func(ctx context.Context) ([]model.Person, error) {
		return s.tmdb.SearchPerson(ctx, data.Query)
	})
	if err != nil {
		s.log.Error("person search failed", "query", data.Query, "err", err)
		return 0, err
	}
	if len(results) == 0 {
		ctx, failures := watchSlips(ctx)
		results = s.fuzzyPeople(ctx, data.Query)
		if err := failures.Err(); err != nil && len(results) == 0 {
			return 0, err
		}
	}
	if len(results) == 0 {
		data.Error = fmt.Sprintf("No person found for %q.", data.Query)
		return 0, nil
	}
	if len(results) > 1 {
		end := min(len(results), maxAlternates+1)
		data.PersonAlternates = results[1:end]
	}
	return results[0].TMDBID, nil
}

// Film caps bound how many of a person's credits the globe resolves so a
// packed filmography cannot stall the page or drown the map. Focused is the
// default lens; all opens the full set at the cost of a slower cold load.
const (
	// focusedTitleCap limits the focused lens to the most-voted credits.
	focusedTitleCap = 30
	// allTitleCap bounds the full lens so an outlier career stays tractable.
	allTitleCap = 80
	// globeWorkers bounds concurrent per-film location lookups.
	globeWorkers = 8
	// pinsBudget is how long an actor globe waits for its lookups. Lookups
	// still running then finish in the background and land in the cache, so
	// the page asks again for them.
	pinsBudget = 3 * time.Second
	// pinsWorkTimeout bounds the background lookups once the reader has the
	// first answer. Every Wikipedia call shares two slots, so a cold globe of
	// thirty titles can take minutes on a slow link, and a lookup cut short
	// is lost.
	pinsWorkTimeout = 5 * time.Minute
	// pinsMaxAge lets the browser and the edge keep a finished globe answer.
	pinsMaxAge = "public, max-age=3600"
	// failMemoTTL is how long a failed title lookup is left alone before it
	// is tried again.
	failMemoTTL = 15 * time.Minute
	// partialRefresh is how old a title's short answer gets before its
	// sources are asked again in the background.
	partialRefresh = 10 * time.Minute
	// answerKeep is how long a title's places are remembered at most,
	// refreshed or not.
	answerKeep = 24 * time.Hour
)

// globeData is everything the movie globe page needs.
type globeData struct {
	// Mode selects the template branch: movie, person, or landing.
	Mode string
	// Title is the movie title.
	Title string
	// Year is the release year, or the run of years for a series, empty
	// when unknown.
	Year string
	// IsTV reports that the title is a series rather than a film.
	IsTV bool
	// MovieURL links back to the title's page.
	MovieURL string
	// Pins is the JSON pin array, marshaled server-side from parsed data.
	Pins template.JS
	// StandIns is the JSON stand-in array: shoots that played another place.
	StandIns template.JS
	// HasStandIns reports that StandIns holds at least one stand-in.
	HasStandIns bool
}

// personGlobeData is everything the person globe shell needs. Pins load
// asynchronously from the pins endpoint, so the shell renders instantly.
type personGlobeData struct {
	// Mode is always "person" here, selecting the template branch.
	Mode string
	// PersonID is the TMDB id the pins endpoint resolves against.
	PersonID int
	// Name is the person's display name.
	Name string
	// PhotoURL is the person's profile image, empty when none exists.
	PhotoURL string
	// PersonURL links back to the person's filmography page.
	PersonURL string
	// Scope is the active lens, focused or all.
	Scope string
}

// globePin is one marker on the globe. Film fields stay empty in movie mode
// and carry the source title in person mode.
type globePin struct {
	// Name is the place label.
	Name string `json:"name"`
	// Source names where the fact came from.
	Source string `json:"source"`
	// Lat is the decimal latitude.
	Lat float64 `json:"lat"`
	// Lon is the decimal longitude.
	Lon float64 `json:"lon"`
	// Maps links the place on Google Maps.
	Maps string `json:"maps"`
	// Earth links the place on Google Earth.
	Earth string `json:"earth"`
	// Film is the film or series the pin belongs to, set only in person mode.
	Film string `json:"film,omitempty"`
	// Year is the title's first release year, set only in person mode.
	Year int `json:"year,omitempty"`
	// MovieURL links the film or series page, set only in person mode.
	MovieURL string `json:"movieUrl,omitempty"`
	// Role is the person's character or job on the title, person mode only.
	Role string `json:"role,omitempty"`
	// Played names the places in the story this shoot is proven to have
	// played, movie mode only.
	Played string `json:"played,omitempty"`
}

// pinsResponse is the JSON payload the person pins endpoint returns.
type pinsResponse struct {
	// Pins are every resolved marker across the scoped filmography.
	Pins []globePin `json:"pins"`
	// Titles counts the films and series that were considered.
	Titles int `json:"titles"`
	// Resolved counts the titles that yielded at least one pin.
	Resolved int `json:"resolved"`
	// Truncated reports that the scope capped a longer filmography.
	Truncated bool `json:"truncated"`
	// Thin reports that every title was looked up and too few have a place.
	Thin bool `json:"thin"`
	// Unplaced lists the titles with no pin on a thin globe.
	Unplaced []unplacedTitle `json:"unplaced,omitempty"`
	// MostlyTV reports that more than half the titles of a thin globe are series.
	MostlyTV bool `json:"mostlyTv,omitempty"`
	// Pending counts the titles still being looked up when the answer went out.
	Pending int `json:"pending"`
}

// handleGlobe dispatches the globe page: a movie's filming pins, a person's
// filmography-wide pins, or the landing prompt when neither is named.
func (s *Server) handleGlobe(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Query().Get("id") != "" || r.URL.Query().Get("tv") != "":
		s.movieGlobe(w, r)
	case r.URL.Query().Get("person") != "" || strings.TrimSpace(r.URL.Query().Get("q")) != "":
		s.personGlobe(w, r)
	default:
		s.render(w, http.StatusOK, "globe.html", globeData{Mode: "landing"})
	}
}

// movieGlobe renders the interactive globe with every resolved filming pin for
// one film, or for one series when the tv parameter names it.
func (s *Server) movieGlobe(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	fetch, idParam := s.tmdb.Movie, r.URL.Query().Get("id")
	if tv := r.URL.Query().Get("tv"); tv != "" {
		fetch, idParam = s.tmdb.Show, tv
	}
	id, err := strconv.Atoi(idParam)
	if err != nil || id <= 0 {
		s.handleNotFound(w, r)
		return
	}
	movie, err := fetch(ctx, id)
	if err != nil {
		s.log.Error("title fetch failed", "id", id, "err", err)
		s.renderMissing(w, r, laterGlobe, err)
		return
	}
	if s.attachPlaces(ctx, movie) {
		w.Header().Set("Cache-Control", "no-store")
	}
	standIns := movie.StandIns
	if standIns == nil {
		standIns = []model.StandIn{}
	}
	rawStandIns, err := json.Marshal(standIns)
	if err != nil {
		s.log.Error("stand-in marshal failed", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	s.render(w, http.StatusOK, "globe.html", globeData{
		Mode:     "movie",
		Title:    movie.Title,
		Year:     movie.YearSpan(),
		IsTV:     movie.IsTV(),
		MovieURL: movie.Path(),
		Pins:     s.pinsJS(moviePins(movie)),
		// Safe as trusted JS: json.Marshal output of typed data, with HTML
		// characters escaped by encoding/json.
		StandIns:    template.JS(rawStandIns),
		HasStandIns: len(standIns) > 0,
	})
}

// moviePins returns a pin for each of the title's exact places. A country or
// state gets none, since its middle is nowhere the title was shot.
func moviePins(m *model.Movie) []globePin {
	played := make(map[string][]string, len(m.StandIns))
	for _, st := range m.StandIns {
		played[st.Shot.Name] = append(played[st.Shot.Name], st.Played.Name)
	}
	pins := make([]globePin, 0, len(m.Locations))
	for _, loc := range m.Locations {
		if !loc.Exact() {
			continue
		}
		pins = append(pins, globePin{
			Name: loc.Name, Source: loc.Source,
			Lat: loc.Latitude, Lon: loc.Longitude,
			Maps: loc.MapsURL, Earth: loc.EarthURL,
			Played: strings.Join(played[loc.Name], ", "),
		})
	}
	return pins
}

// personGlobe renders the shell for a person's filming globe. The heavy pin
// resolution runs in handleGlobePins so the map paints before the lookups
// finish.
func (s *Server) personGlobe(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := s.resolveGlobePerson(ctx, r)
	if err != nil {
		s.renderMissing(w, r, laterGlobe, err)
		return
	}
	if id <= 0 {
		s.handleNotFound(w, r)
		return
	}
	person, err := s.tmdb.Person(ctx, id)
	if err != nil {
		s.log.Error("person fetch failed", "id", id, "err", err)
		s.renderMissing(w, r, laterGlobe, err)
		return
	}
	scope := "focused"
	if r.URL.Query().Get("scope") == "all" {
		scope = "all"
	}
	s.render(w, http.StatusOK, "globe.html", personGlobeData{
		Mode:      "person",
		PersonID:  id,
		Name:      person.Name,
		PhotoURL:  person.PhotoURL,
		PersonURL: personPath(id),
		Scope:     scope,
	})
}

// resolveGlobePerson picks the person id from the person parameter or the top
// name-search match. It returns 0 when there is none, and an error when TMDB
// could not be asked.
func (s *Server) resolveGlobePerson(ctx context.Context, r *http.Request) (int, error) {
	if idStr := r.URL.Query().Get("person"); idStr != "" {
		id, err := strconv.Atoi(idStr)
		if err != nil {
			return 0, nil //nolint:nilerr // A number that is none names no one.
		}
		return id, nil
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if query == "" {
		return 0, nil
	}
	ctx, failures := watchSlips(ctx)
	results, err := s.tmdb.SearchPerson(ctx, query)
	if err != nil {
		s.log.Error("globe person search failed", "query", query, "err", err)
		return 0, err
	}
	if len(results) == 0 {
		results = s.fuzzyPeople(ctx, query)
	}
	if len(results) == 0 {
		return 0, failures.Err()
	}
	return results[0].TMDBID, nil
}

// handleGlobePins resolves and returns every filming pin across a person's
// scoped filmography as JSON.
func (s *Server) handleGlobePins(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := strconv.Atoi(r.URL.Query().Get("person"))
	if err != nil {
		http.Error(w, "bad person id", http.StatusBadRequest)
		return
	}
	start := time.Now()
	person, err := s.tmdb.Person(ctx, id)
	if err != nil {
		s.log.Error("globe person fetch failed", "id", id, "err", err)
		http.Error(w, "person load failed", http.StatusBadGateway)
		return
	}

	limit := focusedTitleCap
	if r.URL.Query().Get("scope") == "all" {
		limit = allTitleCap
	}
	fetched := time.Now()
	credits, truncated := firstCredits(personGlobeCredits(person.Credits, actedOrDirected), limit)
	tally := s.resolveCreditPins(ctx, credits)
	if tally.Resolved+tally.Pending+tally.Partial == 0 {
		// None of those has a place, so everything they worked on counts, as on
		// their page.
		credits, truncated = firstCredits(personGlobeCredits(person.Credits, workedOn), limit)
		tally = s.resolveCreditPins(ctx, credits)
	}
	// An answer with titles still pending, or with titles a failed source
	// left short, must never be cached, by the browser or the edge, or the
	// next ask gets the same partial answer back instead of what was found
	// since.
	if tally.Pending > 0 || tally.Partial > 0 {
		w.Header().Set("Cache-Control", "no-store")
	} else {
		w.Header().Set("Cache-Control", pinsMaxAge)
	}
	// Server-Timing splits the person fetch from the pin lookups, so a slow
	// globe can be traced from the browser without server access.
	w.Header().Set("Server-Timing", fmt.Sprintf("person;dur=%d, pins;dur=%d",
		fetched.Sub(start).Milliseconds(), time.Since(fetched).Milliseconds()))
	thin := tally.Pending+tally.Partial == 0 && personThin(tally.Resolved, len(credits))
	answer := pinsResponse{
		Pins:      tally.Pins,
		Titles:    len(credits),
		Resolved:  tally.Resolved,
		Truncated: truncated,
		Thin:      thin,
		Pending:   tally.Pending,
	}
	if thin {
		answer.Unplaced, answer.MostlyTV = unplacedTitles(tally.Unplaced), mostlyTV(credits)
	}
	s.writeJSON(w, answer)
}

// firstCredits returns the first limit credits, and whether there are more.
func firstCredits(credits []model.Credit, limit int) ([]model.Credit, bool) {
	if len(credits) > limit {
		return credits[:limit], true
	}
	return credits, false
}

// personGlobeCredits keeps the film and series credits that counts picks, most
// famous first, deduped so the same title is never resolved twice. A series the
// person worked on for a single episode is dropped: a guest spot would pin a
// whole show's locations on someone who filmed one day of it.
func personGlobeCredits(credits []model.Credit, counts func(model.Credit) bool) []model.Credit {
	type titleKey struct {
		// kind is the credit medium, since film and series ids overlap.
		kind string
		// id is the TMDB id within that medium.
		id int
	}
	seen := make(map[titleKey]bool, len(credits))
	titles := make([]model.Credit, 0, len(credits))
	for _, c := range credits {
		key := titleKey{kind: c.Kind, id: c.TMDBID}
		switch {
		case c.TMDBID == 0 || seen[key] || !counts(c):
			continue
		case c.Kind == model.MediaTV && c.Episodes == 1:
			continue
		case c.Kind != "movie" && c.Kind != model.MediaTV:
			continue
		}
		seen[key] = true
		titles = append(titles, c)
	}
	sort.SliceStable(titles, func(i, j int) bool { return titles[i].Votes > titles[j].Votes })
	return titles
}

// pinTally is what an actor globe's lookups found within the budget.
type pinTally struct {
	// Pins are the located pins, tagged with their titles.
	Pins []globePin
	// Resolved counts the titles that produced at least one pin.
	Resolved int
	// Pending counts the titles still being looked up.
	Pending int
	// Partial counts the finished titles a failed source may have left short.
	Partial int
	// Unplaced lists the finished titles that produced no pin.
	Unplaced []model.Credit
}

// resolveCreditPins looks up filming locations for each credit concurrently
// and flattens them into globe pins tagged with their title. It waits at most
// pinsBudget, then tallies the pins found so far and the titles resolved,
// still pending, and left partial. Lookups still
// running carry on in the background, so their answers are cached for the
// next request, and a title another globe is already looking up waits on
// that lookup instead of starting its own.
func (s *Server) resolveCreditPins(ctx context.Context, credits []model.Credit) pinTally {
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), pinsWorkTimeout)
	results := make([][]globePin, len(credits))
	done := make([]bool, len(credits))
	partial := make([]bool, len(credits))
	var mu sync.Mutex
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		defer cancel()
		sem := make(chan struct{}, globeWorkers)
		var wg sync.WaitGroup
		for i, credit := range credits {
			select {
			case sem <- struct{}{}:
			case <-work.Done():
				continue
			}
			wg.Add(1)
			go func(idx int, c model.Credit) {
				defer wg.Done()
				defer func() { <-sem }()
				got, short, ok := s.titlePins(work, c)
				if !ok {
					return
				}
				mu.Lock()
				results[idx], done[idx], partial[idx] = got, true, short
				mu.Unlock()
			}(i, credit)
		}
		wg.Wait()
	}()

	budget := time.NewTimer(s.pinsBudget)
	defer budget.Stop()
	select {
	case <-finished:
	case <-budget.C:
	case <-ctx.Done():
	}

	mu.Lock()
	defer mu.Unlock()
	tally := pinTally{Pins: make([]globePin, 0)}
	for i, r := range results {
		if !done[i] {
			tally.Pending++
			continue
		}
		if partial[i] {
			tally.Partial++
		}
		if len(r) > 0 {
			tally.Resolved++
			tally.Pins = append(tally.Pins, r...)
		} else {
			tally.Unplaced = append(tally.Unplaced, credits[i])
		}
	}
	return tally
}

// titlePins resolves one film or series credit to its exact filming pins,
// tagged with the title, year, page link, and the person's role. It returns
// nil when the title has no IMDB id or no exact place, reports
// whether a failed source may have left the pins short, and reports false
// when ctx ends while the title's place lookup is still running.
func (s *Server) titlePins(ctx context.Context, c model.Credit) ([]globePin, bool, bool) {
	located, _, err := s.creditLocated(ctx, c)
	if err != nil {
		return nil, true, !errors.Is(err, errStillLooking)
	}
	if located == nil {
		return nil, false, true
	}
	role := c.Character
	if role == "" {
		role = c.Job
	}
	movieURL := c.Path()
	pins := make([]globePin, 0, len(located.Filming))
	for _, loc := range located.Filming {
		if !loc.Exact() {
			continue
		}
		pins = append(pins, globePin{
			Name: loc.Name, Source: loc.Source,
			Lat: loc.Latitude, Lon: loc.Longitude,
			Maps: loc.MapsURL, Earth: loc.EarthURL,
			Film: c.Title, Year: c.Year, MovieURL: movieURL, Role: role,
		})
	}
	return pins, located.Partial, true
}

var (
	// errStillLooking means the caller stopped waiting for a title's places.
	errStillLooking = errors.New("place lookup still running")
	// errLookupFailed means a source failed to say where a title was shot.
	errLookupFailed = errors.New("place lookup failed")
)

// creditLocated looks up the places of one film or series credit, sharing
// the lookup with any globe already asking for the same title, and returns
// them with the title's IMDB id. It returns nil places when the title is
// unknown or has no IMDB id, errLookupFailed when a source failed now or a
// short while ago, and errStillLooking when ctx ends while the lookup is
// still running.
func (s *Server) creditLocated(ctx context.Context, c model.Credit) (*locate.Located, string, error) {
	fetch := s.tmdb.Movie
	if c.Kind == model.MediaTV {
		fetch = s.tmdb.Show
	}
	movie, err := fetch(ctx, c.TMDBID)
	if err != nil && !errors.Is(err, tmdb.ErrNotFound) {
		return nil, "", fmt.Errorf("%w: %w", errLookupFailed, err)
	}
	if err != nil || movie.IMDBID == "" {
		return nil, "", nil
	}
	if _, failed := s.failed.Get(movie.IMDBID); failed {
		return nil, movie.IMDBID, errLookupFailed
	}
	located, ok := s.titleLookups.Do(ctx, movie.IMDBID, func(ctx context.Context) *locate.Located {
		located, err := s.locateTitle(ctx, movie.IMDBID, movie.Genres)
		if err != nil {
			// A lookup cut off by its deadline is not the title's fault, so
			// only an upstream failure is remembered.
			if ctx.Err() == nil {
				s.failed.Put(movie.IMDBID, struct{}{})
			}
			return nil
		}
		return located
	})
	switch {
	case !ok:
		return nil, movie.IMDBID, errStillLooking
	case located == nil:
		return nil, movie.IMDBID, errLookupFailed
	}
	return located, movie.IMDBID, nil
}

// writeJSON marshals a value as the JSON body of a successful response.
func (s *Server) writeJSON(w http.ResponseWriter, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		s.log.Error("json marshal failed", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(raw)
}

// pageMaxAge keeps a rendered page for a minute in the browser and ten at the
// edge. Without it the edge kept pages four hours, so a release took that
// long to reach anyone who had loaded the site.
const pageMaxAge = "public, max-age=60, s-maxage=600"

// render executes a page template into a buffer so a failure can become a
// clean 500 instead of a half-written page. A page with no cache header of
// its own gets pageMaxAge when it rendered fine and no-store when it did not,
// so an error page is never kept.
func (s *Server) render(w http.ResponseWriter, status int, name string, data any) {
	var buf bytes.Buffer
	if err := s.tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		s.log.Error("template render failed", "template", name, "err", err)
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if w.Header().Get("Cache-Control") == "" {
		cache := pageMaxAge
		if status != http.StatusOK {
			cache = "no-store"
		}
		w.Header().Set("Cache-Control", cache)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}
