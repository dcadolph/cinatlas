// Package model holds the shared types the cinatlas packages exchange.
package model

import (
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/dcadolph/cinatlas/internal/fold"
)

// MediaTV marks a title as a television series. Films leave Media empty.
const MediaTV = "tv"

// Movie is a film or television series with the facts cinatlas reports about
// it. A series sets Media to MediaTV and fills Series; everything else reads
// the same for both.
type Movie struct {
	// CategoryURL links the Wikipedia category that alone records the title at
	// the place asked about, empty when more than a category does.
	CategoryURL string `json:"-"`
	// TMDBID is the Movie Database identifier, unique within its medium.
	TMDBID int `json:"tmdbId"`
	// Media is MediaTV for a series, empty for a film.
	Media string `json:"media,omitempty"`
	// Series holds the facts only a series has, nil for a film.
	Series *Series `json:"series,omitempty"`
	// IMDBID is the IMDB title identifier, such as tt0083658.
	IMDBID string `json:"imdbId,omitempty"`
	// Title is the primary display title.
	Title string `json:"title"`
	// Year is the release year, zero when unknown.
	Year int `json:"year,omitempty"`
	// ReleaseDate is the ISO release date, empty when unknown.
	ReleaseDate string `json:"releaseDate,omitempty"`
	// Directors lists every credited director in credit order, empty when
	// unknown.
	Directors []Person `json:"directors,omitempty"`
	// Twin reports that another title in the same list has this name and year.
	Twin bool `json:"-"`
	// DirectedBy names the directors a list shows beside the year to tell a twin
	// apart, empty for any other title.
	DirectedBy string `json:"-"`
	// Overview is the one-paragraph synopsis, empty when unknown.
	Overview string `json:"overview,omitempty"`
	// Tagline is the marketing one-liner, empty when unknown.
	Tagline string `json:"tagline,omitempty"`
	// Runtime is the length in minutes, zero when unknown.
	Runtime int `json:"runtime,omitempty"`
	// Rating is the TMDB average vote from 0 to 10, zero when unknown.
	Rating float64 `json:"rating,omitempty"`
	// Votes counts the TMDB votes behind Rating, zero when unknown.
	Votes int `json:"votes,omitempty"`
	// Popularity is the TMDB popularity score, zero when unknown.
	Popularity float64 `json:"popularity,omitempty"`
	// Certification is the US certification such as PG, empty when unknown.
	Certification string `json:"certification,omitempty"`
	// Genres lists the genre names.
	Genres []string `json:"genres,omitempty"`
	// PosterURL is the poster image, empty when none exists.
	PosterURL string `json:"posterUrl,omitempty"`
	// BackdropURL is the wide backdrop image, empty when none exists.
	BackdropURL string `json:"backdropUrl,omitempty"`
	// WikidataURL links the filming places of the title's Wikidata entry, where
	// anyone can add one. It is empty when the entry is unknown.
	WikidataURL string `json:"wikidataUrl,omitempty"`
	// Animated reports that the title is drawn rather than shot, so it has no
	// filming places beyond the ones its own article names.
	Animated bool `json:"animated,omitempty"`
	// Cast lists the billed people in order.
	Cast []Person `json:"cast,omitempty"`
	// Locations lists resolved filming locations.
	Locations []Location `json:"locations,omitempty"`
	// SetIn lists where the story takes place, distinct from where it filmed.
	SetIn []Location `json:"setIn,omitempty"`
	// StandIns lists the filming places that played a different place in the
	// story, each paired with the place it played.
	StandIns []StandIn `json:"standIns,omitempty"`
	// Availability lists the ways to watch, by service and access kind, for
	// WatchRegion. Empty when nothing is on record there.
	Availability []Availability `json:"availability,omitempty"`
	// WatchRegion is the two-letter country the availability applies to.
	WatchRegion string `json:"watchRegion,omitempty"`
	// WatchURL links the region's TMDB watch page, which lists every service
	// and links out to JustWatch. Empty when the region has no data.
	WatchURL string `json:"watchUrl,omitempty"`
	// WatchUnknown reports that availability could not be fetched, so an
	// empty Availability means nothing is known, not that nothing streams.
	WatchUnknown bool `json:"watchUnknown,omitempty"`
	// IMDBURL is the deep link to the IMDB title page.
	IMDBURL string `json:"imdbUrl,omitempty"`
	// Unlisted reports that TMDB was asked and has no such title. It is false
	// when the question could not be answered.
	Unlisted bool `json:"-"`
	// IMDBLocationsURL is the deep link to the IMDB filming-locations page.
	IMDBLocationsURL string `json:"imdbLocationsUrl,omitempty"`
	// Trailer is the YouTube video id of the title's best trailer, empty when
	// TMDB lists none.
	Trailer string `json:"trailer,omitempty"`
}

// Series holds the facts only a television series has.
type Series struct {
	// Seasons counts the seasons aired or announced.
	Seasons int `json:"seasons,omitempty"`
	// Episodes counts the episodes aired or announced.
	Episodes int `json:"episodes,omitempty"`
	// Networks lists the networks or services that carry it first.
	Networks []string `json:"networks,omitempty"`
	// Creators lists the credited creators.
	Creators []Person `json:"creators,omitempty"`
	// Status is TMDB's status, such as Ended or Returning Series.
	Status string `json:"status,omitempty"`
	// EndYear is the year the last episode aired, zero while it is still
	// running or when unknown.
	EndYear int `json:"endYear,omitempty"`
}

// DirectorNames returns the names of the title's directors.
func (m Movie) DirectorNames() []string {
	names := make([]string, len(m.Directors))
	for i, d := range m.Directors {
		names[i] = d.Name
	}
	return names
}

// IsTV reports whether the title is a television series.
func (m Movie) IsTV() bool {
	return m.Media == MediaTV
}

// Path returns the site path of the title's page.
func (m Movie) Path() string {
	if m.IsTV() {
		return titlePath("/tv/", m.TMDBID, m.Title)
	}
	return titlePath("/movie/", m.TMDBID, m.Title)
}

// Link returns the best address for the title: its page here, else the address
// that finds that page by IMDB id. It is empty when TMDB has no such title,
// since there is no page here.
func (m Movie) Link() string {
	switch {
	case m.TMDBID > 0:
		return m.Path()
	case m.IMDBID != "" && !m.Unlisted:
		return "/movie?imdb=" + url.QueryEscape(m.IMDBID)
	}
	return ""
}

// titlePath returns the address of a title's page under dir: its id, then
// its name for people to read. The id alone finds the page.
func titlePath(dir string, id int, name string) string {
	path := dir + strconv.Itoa(id)
	if slug := fold.Slug(name); slug != "" {
		path += "-" + slug
	}
	return path
}

// GlobePath returns the site path of the title's globe.
func (m Movie) GlobePath() string {
	if m.IsTV() {
		return "/globe?tv=" + strconv.Itoa(m.TMDBID)
	}
	return "/globe?id=" + strconv.Itoa(m.TMDBID)
}

// YearSpan renders the years a title covers: "1995" for a film, "2008–2013"
// for a finished series, "2019–" for one still running, and "" when the start
// year is unknown.
func (m Movie) YearSpan() string {
	if m.Year == 0 {
		return ""
	}
	start := strconv.Itoa(m.Year)
	if !m.IsTV() || m.Series == nil {
		return start
	}
	switch {
	case m.Series.EndYear == 0 && !m.Series.Ended():
		return start + "–"
	case m.Series.EndYear == 0 || m.Series.EndYear == m.Year:
		return start
	default:
		return start + "–" + strconv.Itoa(m.Series.EndYear)
	}
}

// Ended reports whether the series has finished for good.
func (s Series) Ended() bool {
	return s.Status == "Ended" || s.Status == "Canceled"
}

// Person is someone credited on a film.
type Person struct {
	// TMDBID is the Movie Database identifier.
	TMDBID int `json:"tmdbId"`
	// IMDBID is the IMDB name identifier, such as nm0000123.
	IMDBID string `json:"imdbId,omitempty"`
	// Name is the display name.
	Name string `json:"name"`
	// Character is the role played, set only in a cast context.
	Character string `json:"character,omitempty"`
	// KnownFor is the department a person is known for, such as Acting.
	KnownFor string `json:"knownFor,omitempty"`
	// KnownTitle is a notable title the person is known for, empty when none.
	KnownTitle string `json:"knownTitle,omitempty"`
	// KnownVotes counts the TMDB votes on the best known of those titles, set
	// only by a blended search.
	KnownVotes int `json:"-"`
	// PhotoURL is the profile image, empty when none exists.
	PhotoURL string `json:"photoUrl,omitempty"`
	// Credits lists notable filmography entries.
	Credits []Credit `json:"credits,omitempty"`
	// IMDBURL is the deep link to the IMDB name page.
	IMDBURL string `json:"imdbUrl,omitempty"`
}

// Credit is one filmography entry for a person.
type Credit struct {
	// TMDBID is the Movie Database identifier of the title.
	TMDBID int `json:"tmdbId,omitempty"`
	// Kind is the credit medium, movie or tv, empty when unknown.
	Kind string `json:"kind,omitempty"`
	// Title is the film or show title.
	Title string `json:"title"`
	// Year is the release year, zero when unknown.
	Year int `json:"year,omitempty"`
	// Character is the role played, empty for crew credits.
	Character string `json:"character,omitempty"`
	// Job is the crew role such as Director, empty for acting credits.
	Job string `json:"job,omitempty"`
	// Votes counts TMDB votes on the title, a durable fame signal.
	Votes int `json:"votes,omitempty"`
	// Episodes counts the series episodes the person worked on, zero for
	// films and when unknown.
	Episodes int `json:"episodes,omitempty"`
	// Rating is the TMDB average vote from 0 to 10, zero when unknown.
	Rating float64 `json:"rating,omitempty"`
	// Genres lists the title's genre names.
	Genres []string `json:"genres,omitempty"`
	// Acting reports the person appeared in the title as cast.
	Acting bool `json:"acting,omitempty"`
	// Crew reports the person worked on the title as crew, such as directing
	// or producing. A title can be both when they did both.
	Crew bool `json:"crew,omitempty"`
	// Out reports that the title has been released and is not adult.
	Out bool `json:"-"`
	// Acted, Directed and Worked report that the title is out and that the
	// person acted in it, directed it, or had any part in it, for more than one
	// episode of a series. Their filming places are counted from these.
	Acted, Directed, Worked bool `json:"-"`
	// PosterURL is the title poster, empty when none exists.
	PosterURL string `json:"posterUrl,omitempty"`
}

// RoleFor returns the role to show under a credit for a person known for the
// given department. An actor's character leads, so Bryan Cranston reads as
// Walter White on Breaking Bad rather than as one of its directors. Anyone
// else leads with the crew job, so a director's cameo does not hide the film
// they directed. Either falls back to the other when it is empty.
func (c Credit) RoleFor(knownFor string) string {
	if knownFor == "Acting" && c.Character != "" {
		return c.Character
	}
	if c.Job != "" {
		return c.Job
	}
	return c.Character
}

// Path returns the site path of the credited title's page, or "" when the
// credit has no TMDB id or an unknown medium.
func (c Credit) Path() string {
	if c.TMDBID == 0 {
		return ""
	}
	switch c.Kind {
	case "movie":
		return titlePath("/movie/", c.TMDBID, c.Title)
	case MediaTV:
		return titlePath("/tv/", c.TMDBID, c.Title)
	default:
		return ""
	}
}

// Location is a real-world place tied to a film.
type Location struct {
	// Name is the human-readable place description.
	Name string `json:"name"`
	// Also is another name of the place, the one the title's article uses, empty
	// when the article uses today's.
	Also string `json:"also,omitempty"`
	// Source names where the fact came from: wikidata, wikipedia, wikipedia
	// category, or country.
	Source string `json:"source,omitempty"`
	// SourceURL links the page the fact came from: the film's Wikidata entry
	// or its Wikipedia article, empty when unknown.
	SourceURL string `json:"sourceUrl,omitempty"`
	// CategoryURL links a Wikipedia category that records the place too, empty
	// when none does or when the category is the source itself.
	CategoryURL string `json:"categoryUrl,omitempty"`
	// Item is the place's Wikidata item id, such as Q90, empty when unknown.
	Item string `json:"-"`
	// Latitude is the decimal latitude, valid only when Resolved is true.
	Latitude float64 `json:"latitude,omitempty"`
	// Longitude is the decimal longitude, valid only when Resolved is true.
	Longitude float64 `json:"longitude,omitempty"`
	// Resolved reports whether coordinates were found for this place.
	Resolved bool `json:"resolved"`
	// Wide marks a place as large as a state, country, or continent, whose
	// coordinates name a region rather than a spot.
	Wide bool `json:"wide,omitempty"`
	// Within lists the item ids of the title's other places that hold this
	// one, empty when none does or when that was not looked up.
	Within []string `json:"-"`
	// City marks a city, and Town a town, village, or municipality. Neither is
	// set when that was not looked up.
	City, Town bool `json:"-"`
	// Unconfirmed reports that no source confirms the title was shot here
	// rather than only set here.
	Unconfirmed bool `json:"-"`
	// CategoryOnly reports that only a Wikipedia category records the place,
	// and the title's article does not back it.
	CategoryOnly bool `json:"-"`
	// Article is where the filming section of the title's article first puts
	// the shoot here, counted from 1, zero when it never does.
	Article int `json:"-"`
	// Seconded reports that a second source records the place.
	Seconded bool `json:"-"`
	// CountryOnly reports that the place is a country that also made the title
	// and has no reference behind it, so it may only copy the title's origin.
	CountryOnly bool `json:"-"`
	// MapsURL links the place on Google Maps.
	MapsURL string `json:"mapsUrl,omitempty"`
	// EarthURL links the place on Google Earth.
	EarthURL string `json:"earthUrl,omitempty"`
}

// Exact reports whether a map can pin the place: it has coordinates, and is
// neither as large as a state nor only the country that made the title.
func (l Location) Exact() bool {
	return l.Resolved && !l.Wide && l.Source != "country"
}

// Grounds says how well a filming place is backed.
type Grounds int

const (
	// GroundsArticle is a place the filming section of the title's article names.
	GroundsArticle Grounds = iota
	// GroundsTwo is a place two sources record.
	GroundsTwo
	// GroundsOne is a place one source records.
	GroundsOne
)

// Grounds returns how well the place is backed.
func (l Location) Grounds() Grounds {
	switch {
	case l.Article > 0:
		return GroundsArticle
	case l.Seconded:
		return GroundsTwo
	}
	return GroundsOne
}

// StandIn is one filming place that played a different place in the story,
// such as a Toronto street standing in for Boston.
type StandIn struct {
	// Shot is where the camera was.
	Shot Location `json:"shot"`
	// Played is the place in the story the shoot stood in for.
	Played Location `json:"played"`
	// KM is the great-circle distance between the two.
	KM float64 `json:"km"`
	// Article links the article that says so.
	Article string `json:"article,omitempty"`
	// Leads marks a stand-in that may sum the title up: a main setting, mostly
	// shot there.
	Leads bool `json:"leads,omitempty"`
}

// Disguise is one place of a title's story and every place that played it.
type Disguise struct {
	// Story names the place on screen.
	Story string
	// Shots lists the stand-ins that played it.
	Shots []StandIn
}

// Disguises groups the title's stand-ins by the place they played, in the
// order each place first appears.
func (m Movie) Disguises() []Disguise {
	var out []Disguise
	index := map[string]int{}
	for _, st := range m.StandIns {
		i, ok := index[st.Played.Name]
		if !ok {
			i = len(out)
			index[st.Played.Name] = i
			out = append(out, Disguise{Story: st.Played.Name})
		}
		out[i].Shots = append(out[i].Shots, st)
	}
	return out
}

// Lead returns the disguise that may sum the title up, with only the filming
// places marked to lead, and reports whether there is one.
func (m Movie) Lead() (Disguise, bool) {
	m.StandIns = slices.DeleteFunc(slices.Clone(m.StandIns), func(st StandIn) bool { return !st.Leads })
	if faked := m.Disguises(); len(faked) > 0 {
		return faked[0], true
	}
	return Disguise{}, false
}

// Access kinds rank how a service offers a title, cheapest for the viewer
// first. Stream means included in a subscription; free and ads cost nothing;
// rent and buy are transactional.
const (
	// AccessStream is included with a paid subscription to the service.
	AccessStream = "stream"
	// AccessFree is watchable at no cost with no ads.
	AccessFree = "free"
	// AccessAds is watchable at no cost with ads.
	AccessAds = "ads"
	// AccessRent is a time-limited paid rental.
	AccessRent = "rent"
	// AccessBuy is a paid purchase to keep.
	AccessBuy = "buy"
)

// accessRank orders access kinds from best to worst for the viewer.
var accessRank = map[string]int{
	AccessStream: 0,
	AccessFree:   1,
	AccessAds:    2,
	AccessRent:   3,
	AccessBuy:    4,
}

// Service is one streaming service a viewer can pay for or watch free in a
// country, with every channel and price tier it is sold as folded in.
type Service struct {
	// Name is the service as viewers know it, such as Paramount Plus.
	Name string `json:"name"`
	// LogoURL is the service logo image, empty when none exists.
	LogoURL string `json:"logo,omitempty"`
}

// Region is a country watch availability can be asked for.
type Region struct {
	// Code is the two-letter country code, such as GB.
	Code string `json:"code"`
	// Name is the English country name, such as United Kingdom.
	Name string `json:"name"`
}

// Watch is where to watch one movie in one region.
type Watch struct {
	// Region is the two-letter country the answer applies to.
	Region string `json:"region"`
	// Availability lists the ways to watch, best for the viewer first. Empty
	// when nothing is on record in the region.
	Availability []Availability `json:"availability,omitempty"`
	// URL links the region's TMDB watch page. Empty when the region has no data.
	URL string `json:"url,omitempty"`
}

// Availability is every way to watch a movie on one service in one region. A
// service that both rents and sells a title is one entry with both kinds, not
// two, so the same provider never appears twice.
type Availability struct {
	// Provider is the streaming service name, such as Netflix or Hulu.
	Provider string `json:"provider"`
	// Kinds lists how the service offers it, best for the viewer first:
	// stream, free, ads, rent, buy. Usually one; rent and buy often pair.
	Kinds []string `json:"kinds"`
	// LogoURL is the service logo image, empty when none exists.
	LogoURL string `json:"logoUrl,omitempty"`
	// Owned reports that the viewer subscribes to this service, set by
	// TagOwnership. Only meaningful when an included kind is present.
	Owned bool `json:"owned,omitempty"`
	// Library reports a service that is free with a public library card,
	// such as Kanopy or Hoopla, as LibraryService decides.
	Library bool `json:"library,omitempty"`
}

// LibraryService reports whether a provider is free to anyone with a card
// from a participating public library.
func LibraryService(provider string) bool {
	for _, service := range []string{"kanopy", "hoopla"} {
		if ServiceMatches(provider, service) {
			return true
		}
	}
	return false
}

// Included reports whether any of the service's kinds need no extra payment
// beyond a subscription the viewer already holds.
func (a Availability) Included() bool {
	for _, k := range a.Kinds {
		if k == AccessStream || k == AccessFree || k == AccessAds {
			return true
		}
	}
	return false
}

// KindLabel joins the kinds for display, such as "rent · buy". A library
// service names the card its free kind needs.
func (a Availability) KindLabel() string {
	kinds := a.Kinds
	if a.Library {
		kinds = make([]string, len(a.Kinds))
		for i, k := range a.Kinds {
			kinds[i] = k
			if k == AccessFree {
				kinds[i] = "free with a library card"
			}
		}
	}
	return strings.Join(kinds, " · ")
}

// bestRank returns the rank of the service's best kind for the viewer, or a
// large value when it has no known kind.
func (a Availability) bestRank() int {
	best := len(accessRank)
	for _, k := range a.Kinds {
		if r, ok := accessRank[k]; ok && r < best {
			best = r
		}
	}
	return best
}

// FoldAdTiers drops each entry that only names a cheaper tier of another
// listed service, such as "Netflix Standard with Ads" beside "Netflix", and
// adds any kind it had that the service lacks. The fold needs the base
// service's name followed by a remainder that says "ads", so "Apple TV Store"
// stays apart from "Apple TV". Order is kept.
func FoldAdTiers(av []Availability) []Availability {
	base := make(map[string]int, len(av))
	for i, a := range av {
		base[strings.ToLower(a.Provider)] = i
	}
	out := make([]Availability, 0, len(av))
	folded := make([][2]int, 0, len(av))
	for i, a := range av {
		if into, ok := adTierOf(a.Provider, base); ok && into != i {
			folded = append(folded, [2]int{i, into})
			continue
		}
		out = append(out, a)
	}
	for _, pair := range folded {
		from, into := pair[0], pair[1]
		name := av[into].Provider
		for j := range out {
			if out[j].Provider != name {
				continue
			}
			for _, k := range av[from].Kinds {
				if !slices.Contains(out[j].Kinds, k) {
					out[j].Kinds = append(out[j].Kinds, k)
				}
			}
		}
	}
	return out
}

// adTierOf returns the index of the service a provider name is an ad tier of,
// found by the longest listed name it starts with at a word.
func adTierOf(provider string, base map[string]int) (int, bool) {
	lower := strings.ToLower(provider)
	words := strings.Fields(lower)
	for n := len(words) - 1; n > 0; n-- {
		head := strings.Join(words[:n], " ")
		i, ok := base[head]
		if !ok {
			continue
		}
		if slices.Contains(words[n:], "ads") {
			return i, true
		}
		return 0, false
	}
	return 0, false
}

// SortAvailability orders entries in place by their best access kind, best for
// the viewer first, then by provider name so output is stable.
func SortAvailability(av []Availability) {
	sort.SliceStable(av, func(i, j int) bool {
		if ri, rj := av[i].bestRank(), av[j].bestRank(); ri != rj {
			return ri < rj
		}
		return strings.ToLower(av[i].Provider) < strings.ToLower(av[j].Provider)
	})
}

// TagOwnership marks each availability whose provider the viewer subscribes
// to, as ServiceMatches decides. It returns how many entries were tagged.
func TagOwnership(av []Availability, services ...string) int {
	tagged := 0
	for i := range av {
		for _, s := range services {
			if ServiceMatches(av[i].Provider, s) {
				av[i].Owned = true
				tagged++
				break
			}
		}
	}
	return tagged
}

// ServiceMatches reports whether a service the viewer named matches a
// provider name. Both are read as their ServiceFamily, case is ignored, "+"
// reads as "plus", and the service must start at a word, so "prime" matches
// "Amazon Prime Video", "disney+" matches "Disney Plus", and "starz" matches
// "Starz Amazon Channel", but "max" does not match "Cinemax" and "apple tv"
// does not match "Starz Apple TV Channel". A blank service matches nothing.
func ServiceMatches(provider, service string) bool {
	p, s := ServiceFamily(provider), ServiceFamily(service)
	if s == "" {
		return false
	}
	for from := 0; from <= len(p)-len(s); {
		i := strings.Index(p[from:], s)
		if i < 0 {
			return false
		}
		at := from + i
		if at == 0 || !isWordByte(p[at-1]) {
			return true
		}
		from = at + 1
	}
	return false
}

// NormalizeService lowercases a name, spells "+" as "plus", and collapses
// runs of spaces, so "Disney+" and "Disney Plus" compare equal.
func NormalizeService(name string) string {
	name = strings.ReplaceAll(strings.ToLower(name), "+", " plus ")
	return strings.Join(strings.Fields(name), " ")
}

// familySuffixes are the trailing words that name a way to buy a service
// rather than the service itself: a channel sold inside another store, or a
// price tier. Longer suffixes come first so "premium plus" wins over
// "premium". prefs.js keeps the same list for matching in the browser.
var familySuffixes = []string{
	"roku premium channel", "apple tv channel", "amazon channel", "standard with ads",
	"basic with ads", "premium plus", "with ads", "premium", "essential", "kids",
}

// ServiceFamily returns the normalized name of the service a provider sells,
// with channel and tier suffixes taken off, so "Paramount+ Amazon Channel",
// "Paramount Plus Premium", and "Paramount Plus" all read "paramount plus". A
// name that is nothing but a suffix is kept whole.
func ServiceFamily(name string) string {
	n := NormalizeService(name)
	for stripped := true; stripped; {
		stripped = false
		for _, suffix := range familySuffixes {
			if rest, ok := strings.CutSuffix(n, " "+suffix); ok && rest != "" {
				n, stripped = rest, true
				break
			}
		}
	}
	return n
}

// isWordByte reports whether b is an ASCII letter or digit.
func isWordByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= '0' && b <= '9'
}

// SortCredits orders credits in place: "az" by title, "new" and "old" by
// year with unknown years last, "rating" by TMDB score, anything else keeps
// fame order.
func SortCredits(credits []Credit, order string) {
	switch order {
	case "az":
		sort.SliceStable(credits, func(i, j int) bool {
			return strings.ToLower(credits[i].Title) < strings.ToLower(credits[j].Title)
		})
	case "new":
		sort.SliceStable(credits, func(i, j int) bool { return credits[i].Year > credits[j].Year })
	case "old":
		sort.SliceStable(credits, func(i, j int) bool {
			if credits[i].Year == 0 || credits[j].Year == 0 {
				return credits[j].Year == 0 && credits[i].Year != 0
			}
			return credits[i].Year < credits[j].Year
		})
	case "rating":
		sort.SliceStable(credits, func(i, j int) bool { return credits[i].Rating > credits[j].Rating })
	}
}

// FilterCreditsByMedia keeps credits of the given medium, "movie" or "tv", or
// all credits when medium is empty.
func FilterCreditsByMedia(credits []Credit, medium string) []Credit {
	if medium != "movie" && medium != "tv" {
		return credits
	}
	kept := make([]Credit, 0, len(credits))
	for _, c := range credits {
		if c.Kind == medium {
			kept = append(kept, c)
		}
	}
	return kept
}

// FilterCreditsByRole keeps acting or crew credits. "acting" keeps titles the
// person appeared in; "crew" keeps titles they worked on behind the camera.
// Any other value keeps all credits.
func FilterCreditsByRole(credits []Credit, role string) []Credit {
	if role != "acting" && role != "crew" {
		return credits
	}
	kept := make([]Credit, 0, len(credits))
	for _, c := range credits {
		if (role == "acting" && c.Acting) || (role == "crew" && c.Crew) {
			kept = append(kept, c)
		}
	}
	return kept
}

// CreditGenres lists the genre names present across the credits, alphabetical.
func CreditGenres(credits []Credit) []string {
	seen := map[string]bool{}
	for _, c := range credits {
		for _, g := range c.Genres {
			seen[g] = true
		}
	}
	out := make([]string, 0, len(seen))
	for g := range seen {
		out = append(out, g)
	}
	sort.Strings(out)
	return out
}

// FilterCreditsByGenre keeps credits carrying the given genre name, or all
// credits when genre is empty.
func FilterCreditsByGenre(credits []Credit, genre string) []Credit {
	if genre == "" {
		return credits
	}
	kept := make([]Credit, 0, len(credits))
	for _, c := range credits {
		for _, g := range c.Genres {
			if g == genre {
				kept = append(kept, c)
				break
			}
		}
	}
	return kept
}

// CreditDecades lists the release decades present, newest first.
func CreditDecades(credits []Credit) []int {
	seen := map[int]bool{}
	for _, c := range credits {
		if c.Year > 0 {
			seen[c.Year/10*10] = true
		}
	}
	out := make([]int, 0, len(seen))
	for d := range seen {
		out = append(out, d)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(out)))
	return out
}

// FilterCreditsByDecade keeps credits released in the given decade, or all
// credits when decade is zero.
func FilterCreditsByDecade(credits []Credit, decade int) []Credit {
	if decade == 0 {
		return credits
	}
	kept := make([]Credit, 0, len(credits))
	for _, c := range credits {
		if c.Year >= decade && c.Year < decade+10 {
			kept = append(kept, c)
		}
	}
	return kept
}

// ResolvedLocation builds a Location with coordinates and map links.
func ResolvedLocation(name, source string, lat, lon float64) Location {
	pair := strconv.FormatFloat(lat, 'f', -1, 64) + "," + strconv.FormatFloat(lon, 'f', -1, 64)
	return Location{
		Name:      name,
		Source:    source,
		Latitude:  lat,
		Longitude: lon,
		Resolved:  true,
		MapsURL:   "https://www.google.com/maps/search/?api=1&query=" + pair,
		EarthURL:  "https://earth.google.com/web/@" + pair + ",1000a,1000d",
	}
}

// UnresolvedLocation builds a Location without coordinates, linking a name
// text search on Google Maps so a known place is never a dead end.
func UnresolvedLocation(name, source string) Location {
	return Location{
		Name:    name,
		Source:  source,
		MapsURL: "https://www.google.com/maps/search/?api=1&query=" + url.QueryEscape(name),
	}
}
