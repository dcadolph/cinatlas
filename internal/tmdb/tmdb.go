// Package tmdb is a client for the Movie Database API. It supplies cast, crew,
// filmography, and the IMDB ids that other packages link against.
package tmdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/dcadolph/cinatlas/internal/imdb"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/throttle"
)

// ErrNoAPIKey reports that no TMDB key was supplied to the constructor.
var ErrNoAPIKey = errors.New("tmdb: api key required")

// ErrNotFound reports that a requested resource does not exist.
var ErrNotFound = errors.New("tmdb: not found")

// ErrRequest reports a failed or non-success API request.
var ErrRequest = errors.New("tmdb: request failed")

// RefusedError reports that TMDB asked the client to come back later.
type RefusedError struct {
	// Status is the answer's HTTP status.
	Status int
	// Wait is how long TMDB asked for.
	Wait time.Duration
}

// Error names the status and the wait.
func (e *RefusedError) Error() string {
	return fmt.Sprintf("status %d: asked to wait %s", e.Status, e.Wait)
}

// defaultBaseURL is the TMDB v3 API root.
const defaultBaseURL = "https://api.themoviedb.org/3"

// imageBaseURL is the TMDB image CDN root.
const imageBaseURL = "https://image.tmdb.org/t/p/"

// defaultRegion is the country used for watch availability when none is set.
const defaultRegion = "US"

// MovieSearcher finds movies matching a free-text query.
type MovieSearcher interface {
	SearchMovie(ctx context.Context, query string) ([]model.Movie, error)
}

// MovieFetcher fetches full details for a single movie by TMDB id.
type MovieFetcher interface {
	Movie(ctx context.Context, id int) (*model.Movie, error)
}

// PersonSearcher finds people matching a free-text query.
type PersonSearcher interface {
	SearchPerson(ctx context.Context, query string) ([]model.Person, error)
}

// PersonFetcher fetches full details for a single person by TMDB id.
type PersonFetcher interface {
	Person(ctx context.Context, id int) (*model.Person, error)
}

// Option configures an HTTPClient at construction time.
type Option func(*HTTPClient)

// WithHTTPClient sets the underlying HTTP client.
func WithHTTPClient(h *http.Client) Option {
	return func(c *HTTPClient) { c.httpClient = h }
}

// WithBaseURL overrides the API root, mainly for tests.
func WithBaseURL(base string) Option {
	return func(c *HTTPClient) { c.baseURL = strings.TrimRight(base, "/") }
}

// WithRegion sets the country whose watch availability Movie reports. An empty
// or whitespace value is ignored, keeping the default.
func WithRegion(region string) Option {
	return func(c *HTTPClient) {
		if r := strings.ToUpper(strings.TrimSpace(region)); r != "" {
			c.region = r
		}
	}
}

// HTTPClient talks to the TMDB API over HTTP.
type HTTPClient struct {
	// key is the TMDB v3 key or v4 read access token.
	key string
	// bearer reports whether key is a v4 token sent as a bearer header.
	bearer bool
	// baseURL is the API root.
	baseURL string
	// region is the country code for watch availability, such as US.
	region string
	// httpClient performs the requests.
	httpClient *http.Client
	// lacking knows which titles TMDB does not have.
	lacking *lacking
	// numbers knows which IMDB titles TMDB's numbers stand for.
	numbers *numbers
}

// New returns an HTTPClient for the given key. It returns ErrNoAPIKey when the
// key is empty so importers can handle the misconfiguration.
func New(key string, opts ...Option) (*HTTPClient, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, ErrNoAPIKey
	}
	c := &HTTPClient{
		key:        key,
		bearer:     strings.Count(key, ".") == 2,
		baseURL:    defaultBaseURL,
		region:     defaultRegion,
		httpClient: &http.Client{Timeout: 15 * time.Second},
		lacking:    newLacking(),
		numbers:    newNumbers(),
	}
	for _, opt := range opts {
		opt(c)
	}
	return c, nil
}

// SearchMovie returns movies matching the query, best match first.
func (c *HTTPClient) SearchMovie(ctx context.Context, query string) ([]model.Movie, error) {
	var out struct {
		Results []movieDTO `json:"results"`
	}
	q := url.Values{"query": {query}}
	if err := c.get(ctx, "/search/movie", q, &out); err != nil {
		return nil, err
	}
	movies := make([]model.Movie, 0, len(out.Results))
	for _, r := range out.Results {
		movies = append(movies, r.toModel())
	}
	return movies, nil
}

// Movie returns full details for the movie with the given id, including the
// director, billed cast, IMDB link, and where to watch it in the client's
// region. Availability is fetched on its own, so it can go stale on a shorter
// clock than the details; when only that fetch fails, the movie still returns
// with WatchUnknown set.
func (c *HTTPClient) Movie(ctx context.Context, id int) (*model.Movie, error) {
	type watchResult struct {
		// watch is the region's availability.
		watch model.Watch
		// err is the fetch error, nil on success.
		err error
	}
	watchCh := make(chan watchResult, 1)
	go func() {
		w, err := c.WatchProviders(ctx, "", id, "")
		watchCh <- watchResult{watch: w, err: err}
	}()
	var dto movieDTO
	q := url.Values{
		"append_to_response":     {"credits,videos"},
		"include_video_language": {trailerLanguages},
	}
	if err := c.get(ctx, "/movie/"+strconv.Itoa(id), q, &dto); err != nil {
		return nil, err
	}
	movie := dto.toModel()
	movie.Trailer = dto.Videos.trailer()
	movie.Director, movie.DirectorID = dto.Credits.director()
	movie.DirectorIDs = dto.Credits.directorIDs()
	movie.Cast = dto.Credits.castModels()
	movie.IMDBURL = imdb.TitleURL(movie.IMDBID)
	movie.IMDBLocationsURL = imdb.LocationsURL(movie.IMDBID)
	movie.WatchRegion = c.region
	wr := <-watchCh
	if wr.err != nil {
		movie.WatchUnknown = true
		return &movie, nil
	}
	movie.Availability, movie.WatchURL = wr.watch.Availability, wr.watch.URL
	return &movie, nil
}

// WatchProviders returns where to watch a title in the region, or in the
// client's own region when region is empty. Media is model.MediaTV for a
// series and empty for a film. A title TMDB holds no record for yields an
// empty answer rather than an error.
func (c *HTTPClient) WatchProviders(ctx context.Context, media string, id int, region string) (model.Watch, error) {
	region = strings.ToUpper(strings.TrimSpace(region))
	if region == "" {
		region = c.region
	}
	w := model.Watch{Region: region}
	var dto providersDTO
	err := c.get(ctx, titlePath(media, id)+"/watch/providers", nil, &dto)
	if errors.Is(err, ErrNotFound) {
		return w, nil
	}
	if err != nil {
		return w, err
	}
	w.Availability, w.URL = dto.forRegion(region)
	return w, nil
}

// WatchRegions returns every country TMDB reports watch availability for,
// sorted by English name.
func (c *HTTPClient) WatchRegions(ctx context.Context) ([]model.Region, error) {
	var dto struct {
		Results []struct {
			Code string `json:"iso_3166_1"`
			Name string `json:"english_name"`
		} `json:"results"`
	}
	q := url.Values{"language": {"en-US"}}
	if err := c.get(ctx, "/watch/providers/regions", q, &dto); err != nil {
		return nil, err
	}
	regions := make([]model.Region, 0, len(dto.Results))
	for _, r := range dto.Results {
		code := strings.ToUpper(strings.TrimSpace(r.Code))
		if code == "" || r.Name == "" {
			continue
		}
		regions = append(regions, model.Region{Code: code, Name: r.Name})
	}
	sort.Slice(regions, func(i, j int) bool { return regions[i].Name < regions[j].Name })
	return regions, nil
}

// Region returns the client's default watch-availability country.
func (c *HTTPClient) Region() string {
	return c.region
}

// Trending returns this week's trending movies.
func (c *HTTPClient) Trending(ctx context.Context) ([]model.Movie, error) {
	return c.movieList(ctx, "/trending/movie/week", nil)
}

// NowPlayingIn returns movies currently in theaters in a region, given as
// an ISO 3166-1 code such as US.
func (c *HTTPClient) NowPlayingIn(ctx context.Context, region string) ([]model.Movie, error) {
	return c.movieList(ctx, "/movie/now_playing", url.Values{"region": {region}})
}

// Recommendations returns movies recommended alongside the given movie.
func (c *HTTPClient) Recommendations(ctx context.Context, id int) ([]model.Movie, error) {
	return c.movieList(ctx, "/movie/"+strconv.Itoa(id)+"/recommendations", nil)
}

// KeywordMatch is one keyword tag the search endpoint returned.
type KeywordMatch struct {
	// ID is the TMDB keyword id discover filters by.
	ID int `json:"id"`
	// Name is the keyword's display name, lowercase on TMDB.
	Name string `json:"name"`
}

// Keyword resolves a theme term to TMDB keyword matches, most relevant first.
// It returns nil when nothing matches, which callers treat as "no constraint".
func (c *HTTPClient) Keyword(ctx context.Context, term string) ([]KeywordMatch, error) {
	term = strings.TrimSpace(term)
	if term == "" {
		return nil, nil
	}
	var out struct {
		Results []KeywordMatch `json:"results"`
	}
	if err := c.get(ctx, "/search/keyword", url.Values{"query": {term}}, &out); err != nil {
		return nil, err
	}
	return out.Results, nil
}

// KeywordIDs returns the ids of the matches that say term, an exact name first.
// Case, spaces, and hyphens are ignored, since TMDB keeps "feel good" beside
// "feelgood". TMDB also suggests tags that only start alike, and those say
// something else, so they are left out.
func KeywordIDs(matches []KeywordMatch, term string) []int {
	want := bareWord(term)
	var exact, near []int
	for _, m := range matches {
		switch {
		case strings.EqualFold(m.Name, term):
			exact = append(exact, m.ID)
		case bareWord(m.Name) == want:
			near = append(near, m.ID)
		}
	}
	return append(exact, near...)
}

// bareWord returns s in lower case with only its letters and digits.
func bareWord(s string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}

// joinIDs renders ids as a separator-joined string for a query parameter.
func joinIDs(ids []int, sep string) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.Itoa(id)
	}
	return strings.Join(parts, sep)
}

// movieList fetches a movie list endpoint with the query q, which may be
// nil, and maps the results in order.
func (c *HTTPClient) movieList(ctx context.Context, path string, q url.Values) ([]model.Movie, error) {
	var out struct {
		Results []movieDTO `json:"results"`
	}
	if err := c.get(ctx, path, q, &out); err != nil {
		return nil, err
	}
	movies := make([]model.Movie, 0, len(out.Results))
	for _, r := range out.Results {
		movies = append(movies, r.toModel())
	}
	return movies, nil
}

// SearchMulti returns the movies, series, and people matching the query in
// TMDB's blended relevance order, plus which kind ranked first.
func (c *HTTPClient) SearchMulti(ctx context.Context, query string) (Multi, error) {
	var out struct {
		Results []multiDTO `json:"results"`
	}
	q := url.Values{"query": {query}}
	if err := c.get(ctx, "/search/multi", q, &out); err != nil {
		return Multi{}, err
	}
	var m Multi
	for _, r := range out.Results {
		switch r.MediaType {
		case "movie":
			m.Movies = append(m.Movies, r.movie())
		case "tv":
			m.Shows = append(m.Shows, r.show())
		case "person":
			m.People = append(m.People, r.person())
		default:
			continue
		}
		if m.First == "" {
			m.First = r.MediaType
		}
	}
	return m, nil
}

// Multi is one blended search, split by kind, each list in relevance order.
type Multi struct {
	// Movies are the film matches.
	Movies []model.Movie
	// Shows are the television series matches.
	Shows []model.Movie
	// People are the person matches.
	People []model.Person
	// First is the kind of the most relevant match: movie, tv, or person.
	First string
}

// multiDTO is one blended search result, movie or person by media type.
type multiDTO struct {
	MediaType    string        `json:"media_type"`
	ID           int           `json:"id"`
	Title        string        `json:"title"`
	ReleaseDate  string        `json:"release_date"`
	FirstAirDate string        `json:"first_air_date"`
	PosterPath   string        `json:"poster_path"`
	Name         string        `json:"name"`
	ProfilePath  string        `json:"profile_path"`
	KnownFor     string        `json:"known_for_department"`
	KnownForArr  []knownForDTO `json:"known_for"`
	VoteCount    int           `json:"vote_count"`
	Adult        bool          `json:"adult"`
}

// knownForDTO is one title a person is known for, movie or tv.
type knownForDTO struct {
	Title     string `json:"title"`
	Name      string `json:"name"`
	VoteCount int    `json:"vote_count"`
}

// firstKnownTitle returns the first known-for title, movie title or tv name,
// empty when the list holds none.
func firstKnownTitle(list []knownForDTO) string {
	for _, k := range list {
		if k.Title != "" {
			return k.Title
		}
		if k.Name != "" {
			return k.Name
		}
	}
	return ""
}

// mostVotes returns the votes of the best known title in the list.
func mostVotes(list []knownForDTO) int {
	most := 0
	for _, k := range list {
		most = max(most, k.VoteCount)
	}
	return most
}

// movie converts a movie-typed result to the shared movie type.
func (m multiDTO) movie() model.Movie {
	return model.Movie{
		TMDBID:      m.ID,
		Title:       m.Title,
		Year:        parseYear(m.ReleaseDate),
		ReleaseDate: m.ReleaseDate,
		PosterURL:   imageURL("w342", m.PosterPath),
		Votes:       m.VoteCount,
	}
}

// person converts a person-typed result to the shared person type.
func (m multiDTO) person() model.Person {
	return model.Person{
		TMDBID:     m.ID,
		Name:       m.Name,
		KnownFor:   m.KnownFor,
		KnownTitle: firstKnownTitle(m.KnownForArr),
		KnownVotes: mostVotes(m.KnownForArr),
		PhotoURL:   imageURL("w185", m.ProfilePath),
	}
}

// FindByIMDB returns the movie or series carrying the given IMDB title id, or
// ErrNotFound when TMDB does not know it. A title TMDB is known to lack is not
// asked about.
func (c *HTTPClient) FindByIMDB(ctx context.Context, imdbID string) (*model.Movie, error) {
	if c.Lacks(imdbID) {
		return nil, ErrNotFound
	}
	out, err := c.find(ctx, imdbID)
	if err != nil {
		return nil, err
	}
	var movie model.Movie
	switch {
	case len(out.MovieResults) > 0:
		movie = out.MovieResults[0].toModel()
	default:
		movie = out.TVResults[0].show()
	}
	movie.IMDBID = imdbID
	movie.IMDBURL = imdb.TitleURL(imdbID)
	return &movie, nil
}

// findDTO is what TMDB files under an IMDB title id.
type findDTO struct {
	// MovieResults holds the film, if it is one.
	MovieResults []movieDTO `json:"movie_results"`
	// TVResults holds the series, if it is one.
	TVResults []multiDTO `json:"tv_results"`
}

// find asks TMDB what it files under an IMDB title id. It returns ErrNotFound
// when there is neither a film nor a series.
func (c *HTTPClient) find(ctx context.Context, imdbID string) (findDTO, error) {
	var out findDTO
	q := url.Values{"external_source": {"imdb_id"}}
	if err := c.get(ctx, "/find/"+url.PathEscape(imdbID), q, &out); err != nil {
		return findDTO{}, err
	}
	if len(out.MovieResults) == 0 && len(out.TVResults) == 0 {
		return findDTO{}, ErrNotFound
	}
	return out, nil
}

// teach remembers what find answered about a title: whether TMDB has it, and
// its number there. A failed request teaches nothing.
func (c *HTTPClient) teach(ctx context.Context, imdbID string, out findDTO, err error) {
	switch {
	case err == nil:
		c.lacking.note(imdbID, true)
	case errors.Is(err, ErrNotFound):
		c.lacking.note(imdbID, false)
		return
	default:
		return
	}
	if len(out.MovieResults) > 0 {
		c.numbers.learn(ctx, imdbID, "movie", out.MovieResults[0].ID)
	} else {
		c.numbers.learn(ctx, imdbID, model.MediaTV, out.TVResults[0].ID)
	}
}

// Adult reports whether TMDB flags the title with the given IMDB id as adult,
// or ErrNotFound when it has no such title. Either answer teaches Lacks, and
// the first TitlesNumbered.
func (c *HTTPClient) Adult(ctx context.Context, imdbID string) (bool, error) {
	out, err := c.find(ctx, imdbID)
	c.teach(ctx, imdbID, out, err)
	switch {
	case err != nil:
		return false, err
	case len(out.MovieResults) > 0:
		return out.MovieResults[0].Adult, nil
	}
	return out.TVResults[0].Adult, nil
}

// IMDBID returns the IMDB id of the film or, for model.MediaTV, the series
// with the given TMDB id, empty when TMDB records none.
func (c *HTTPClient) IMDBID(ctx context.Context, media string, id int) (string, error) {
	var out externalIDsDTO
	if err := c.get(ctx, titlePath(media, id)+"/external_ids", nil, &out); err != nil {
		return "", err
	}
	return out.IMDBID, nil
}

// SearchPerson returns people matching the query, best match first.
func (c *HTTPClient) SearchPerson(ctx context.Context, query string) ([]model.Person, error) {
	var out struct {
		Results []personDTO `json:"results"`
	}
	q := url.Values{"query": {query}}
	if err := c.get(ctx, "/search/person", q, &out); err != nil {
		return nil, err
	}
	people := make([]model.Person, 0, len(out.Results))
	for _, r := range out.Results {
		people = append(people, r.toModel())
	}
	return people, nil
}

// Person returns full details for the person with the given id, including a
// year-sorted filmography and IMDB link.
func (c *HTTPClient) Person(ctx context.Context, id int) (*model.Person, error) {
	var dto personDTO
	q := url.Values{"append_to_response": {"combined_credits"}}
	if err := c.get(ctx, "/person/"+strconv.Itoa(id), q, &dto); err != nil {
		return nil, err
	}
	person := dto.toModel()
	person.Credits = dto.CombinedCredits.creditModels(c.genreMap(ctx), time.Now().UTC().Format(time.DateOnly))
	person.IMDBURL = imdb.NameURL(person.IMDBID)
	return &person, nil
}

// genreMap fetches the movie and television genre lists and merges them into
// one id-to-name map. It is best effort: on any error it returns an empty map
// so a person still loads, just without genre labels. Responses cache, so the
// two extra calls are paid once.
func (c *HTTPClient) genreMap(ctx context.Context) map[int]string {
	out := make(map[int]string)
	for _, path := range []string{"/genre/movie/list", "/genre/tv/list"} {
		var list struct {
			Genres []genreDTO `json:"genres"`
		}
		if err := c.get(ctx, path, nil, &list); err != nil {
			continue
		}
		for _, g := range list.Genres {
			out[g.ID] = g.Name
		}
	}
	return out
}

// MovieGenreIDs resolves movie genre names to TMDB genre ids, case insensitive, in
// the order given. Names the movie genre list does not hold are skipped. It is
// best effort: when the list cannot be fetched it returns nil.
func (c *HTTPClient) MovieGenreIDs(ctx context.Context, names []string) []int {
	if len(names) == 0 {
		return nil
	}
	var list struct {
		Genres []genreDTO `json:"genres"`
	}
	if err := c.get(ctx, "/genre/movie/list", nil, &list); err != nil {
		return nil
	}
	byName := make(map[string]int, len(list.Genres))
	for _, g := range list.Genres {
		byName[strings.ToLower(g.Name)] = g.ID
	}
	var ids []int
	for _, name := range names {
		if id, ok := byName[strings.ToLower(strings.TrimSpace(name))]; ok {
			ids = append(ids, id)
		}
	}
	return ids
}

// get performs a GET against the API and decodes the JSON body into out. It
// adds the key to a copy of q, so callers may share one query across
// concurrent requests.
func (c *HTTPClient) get(ctx context.Context, path string, q url.Values, out any) error {
	q = maps.Clone(q)
	if q == nil {
		q = url.Values{}
	}
	if !c.bearer {
		q.Set("api_key", c.key)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path+"?"+q.Encode(), nil)
	if err != nil {
		return fmt.Errorf("%w: build request: %w", ErrRequest, err)
	}
	req.Header.Set("Accept", "application/json")
	if c.bearer {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		// The client's own error quotes the whole address, key included.
		var addressed *url.Error
		if errors.As(err, &addressed) {
			err = addressed.Err
		}
		return fmt.Errorf("%w: %s: %w", ErrRequest, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		return fmt.Errorf("%w: %w", ErrRequest,
			&RefusedError{Status: resp.StatusCode, Wait: throttle.PauseFor(resp.Header.Get("Retry-After"))})
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%w: status %d", ErrRequest, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("%w: decode: %w", ErrRequest, err)
	}
	return nil
}

// movieDTO is the subset of the TMDB movie payload cinatlas reads.
type movieDTO struct {
	ID           int        `json:"id"`
	Title        string     `json:"title"`
	ReleaseDate  string     `json:"release_date"`
	IMDBID       string     `json:"imdb_id"`
	Overview     string     `json:"overview"`
	Tagline      string     `json:"tagline"`
	Runtime      int        `json:"runtime"`
	VoteAverage  float64    `json:"vote_average"`
	VoteCount    int        `json:"vote_count"`
	Popularity   float64    `json:"popularity"`
	Genres       []genreDTO `json:"genres"`
	GenreIDs     []int      `json:"genre_ids"`
	PosterPath   string     `json:"poster_path"`
	BackdropPath string     `json:"backdrop_path"`
	Credits      creditsDTO `json:"credits"`
	Videos       videosDTO  `json:"videos"`
	Adult        bool       `json:"adult"`
}

// providersDTO holds watch availability keyed by two-letter country code.
type providersDTO struct {
	Results map[string]regionProvidersDTO `json:"results"`
}

// forRegion returns the availability entries for the region and the watch-page
// link. Each provider appears once, its kinds merged and ordered best first, so
// a service that both rents and sells shows as one entry. Both are empty when
// the region has no data.
func (p providersDTO) forRegion(region string) ([]model.Availability, string) {
	region = strings.ToUpper(strings.TrimSpace(region))
	r, ok := p.Results[region]
	if !ok {
		return nil, ""
	}
	// byProvider dedupes on name; order preserves first-seen, and the tiers
	// are visited best-kind first, so each entry's kinds land best first.
	byProvider := make(map[string]*model.Availability)
	order := make([]string, 0)
	add := func(tier []providerDTO, kind string) {
		for _, prov := range tier {
			entry, ok := byProvider[prov.Name]
			if !ok {
				entry = &model.Availability{
					Provider: prov.Name,
					LogoURL:  imageURL("w92", prov.LogoPath),
					Library:  model.LibraryService(prov.Name),
				}
				byProvider[prov.Name] = entry
				order = append(order, prov.Name)
			}
			entry.Kinds = append(entry.Kinds, kind)
		}
	}
	add(r.Flatrate, model.AccessStream)
	add(r.Free, model.AccessFree)
	add(r.Ads, model.AccessAds)
	add(r.Rent, model.AccessRent)
	add(r.Buy, model.AccessBuy)
	if len(order) == 0 {
		return nil, r.Link
	}
	av := make([]model.Availability, 0, len(order))
	for _, name := range order {
		av = append(av, *byProvider[name])
	}
	av = model.FoldAdTiers(av)
	model.SortAvailability(av)
	return av, r.Link
}

// regionProvidersDTO is the watch availability for one country, split by the
// kind of access each service offers.
type regionProvidersDTO struct {
	Link     string        `json:"link"`
	Flatrate []providerDTO `json:"flatrate"`
	Free     []providerDTO `json:"free"`
	Ads      []providerDTO `json:"ads"`
	Rent     []providerDTO `json:"rent"`
	Buy      []providerDTO `json:"buy"`
}

// providerDTO is one streaming service offering a title.
type providerDTO struct {
	Name     string `json:"provider_name"`
	LogoPath string `json:"logo_path"`
}

// genreDTO is one genre tag, carrying the id used by credit genre lists.
type genreDTO struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// toModel converts the DTO to the shared movie type.
func (m movieDTO) toModel() model.Movie {
	var genres []string
	for _, g := range m.Genres {
		genres = append(genres, g.Name)
	}
	return model.Movie{
		TMDBID:      m.ID,
		IMDBID:      m.IMDBID,
		Title:       m.Title,
		Year:        parseYear(m.ReleaseDate),
		ReleaseDate: m.ReleaseDate,
		Overview:    m.Overview,
		Tagline:     m.Tagline,
		Runtime:     m.Runtime,
		Rating:      m.VoteAverage,
		Votes:       m.VoteCount,
		Popularity:  m.Popularity,
		Genres:      genres,
		PosterURL:   imageURL("w342", m.PosterPath),
		BackdropURL: imageURL("w1280", m.BackdropPath),
	}
}

// creditsDTO holds a movie's cast and crew.
type creditsDTO struct {
	Cast []castDTO `json:"cast"`
	Crew []crewDTO `json:"crew"`
}

// director returns the name and person id of the first credited director, or
// empty and zero when there is none.
func (c creditsDTO) director() (string, int) {
	for _, m := range c.Crew {
		if m.Job == "Director" {
			return m.Name, m.ID
		}
	}
	return "", 0
}

// directorIDs returns the person ids of every credited director, once each, in
// credit order.
func (c creditsDTO) directorIDs() []int {
	var ids []int
	seen := map[int]bool{}
	for _, m := range c.Crew {
		if m.Job == "Director" && m.ID != 0 && !seen[m.ID] {
			seen[m.ID] = true
			ids = append(ids, m.ID)
		}
	}
	return ids
}

// castModels converts billed cast to the shared person type.
func (c creditsDTO) castModels() []model.Person {
	people := make([]model.Person, 0, len(c.Cast))
	for _, m := range c.Cast {
		people = append(people, model.Person{
			TMDBID:    m.ID,
			Name:      m.Name,
			Character: m.Character,
			PhotoURL:  imageURL("w185", m.ProfilePath),
		})
	}
	return people
}

// castDTO is one acting credit on a movie.
type castDTO struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Character   string `json:"character"`
	ProfilePath string `json:"profile_path"`
}

// crewDTO is one crew credit on a movie.
type crewDTO struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	Job  string `json:"job"`
}

// personDTO is the subset of the TMDB person payload cinatlas reads.
type personDTO struct {
	ID              int              `json:"id"`
	Name            string           `json:"name"`
	IMDBID          string           `json:"imdb_id"`
	KnownFor        string           `json:"known_for_department"`
	ProfilePath     string           `json:"profile_path"`
	KnownForArr     []knownForDTO    `json:"known_for"`
	CombinedCredits combinedCredited `json:"combined_credits"`
}

// toModel converts the DTO to the shared person type. Search results carry a
// known-for list and full lookups do not, so KnownTitle is set only for the former.
func (p personDTO) toModel() model.Person {
	return model.Person{
		TMDBID:     p.ID,
		IMDBID:     p.IMDBID,
		Name:       p.Name,
		KnownFor:   p.KnownFor,
		KnownTitle: firstKnownTitle(p.KnownForArr),
		PhotoURL:   imageURL("w185", p.ProfilePath),
	}
}

// combinedCredited holds a person's acting and crew credits across titles.
type combinedCredited struct {
	Cast []personCreditDTO `json:"cast"`
	Crew []personCreditDTO `json:"crew"`
}

// creditModels flattens acting and crew credits into one list ordered by
// fame, merging repeat credits on the same title into one entry with joined
// roles and both the acting and crew flags set as appropriate. The genres map
// turns TMDB genre ids into names. Self appearances on talk shows,
// documentaries, and archive footage are dropped: they are not the person's
// work. Today is the date as yyyy-mm-dd, after which a title is not out yet.
func (c combinedCredited) creditModels(genres map[int]string, today string) []model.Credit {
	credits := make([]model.Credit, 0, len(c.Cast)+len(c.Crew))
	index := make(map[string]int, len(c.Cast)+len(c.Crew))
	add := func(credit model.Credit) {
		key := fmt.Sprintf("%s/%d/%s", credit.Kind, credit.TMDBID, credit.Title)
		if at, ok := index[key]; ok {
			merged := &credits[at]
			if credit.Job != "" {
				if merged.Job != "" {
					merged.Job += ", " + credit.Job
				} else {
					merged.Job = credit.Job
				}
			}
			if merged.Character == "" {
				merged.Character = credit.Character
			}
			merged.Acting = merged.Acting || credit.Acting
			merged.Crew = merged.Crew || credit.Crew
			merged.Acted = merged.Acted || credit.Acted
			merged.Directed = merged.Directed || credit.Directed
			merged.Worked = merged.Worked || credit.Worked
			merged.Episodes = max(merged.Episodes, credit.Episodes)
			if len(merged.Genres) == 0 {
				merged.Genres = credit.Genres
			}
			return
		}
		index[key] = len(credits)
		credits = append(credits, credit)
	}
	for _, m := range c.Cast {
		if m.selfAppearance() {
			continue
		}
		credit := m.toModel(genres)
		credit.Acting, credit.Out = true, m.out(today)
		credit.Worked = credit.Out && !m.guest()
		credit.Acted = credit.Worked
		add(credit)
	}
	for _, m := range c.Crew {
		credit := m.toModel(genres)
		credit.Crew, credit.Out = true, m.out(today)
		credit.Worked = credit.Out && !m.guest()
		credit.Directed = credit.Worked && (m.Job == "Director" || m.Job == "Co-Director")
		add(credit)
	}
	sort.SliceStable(credits, func(i, j int) bool {
		if credits[i].Votes != credits[j].Votes {
			return credits[i].Votes > credits[j].Votes
		}
		return credits[i].Year > credits[j].Year
	})
	return credits
}

// personCreditDTO is one filmography entry, movie or television.
type personCreditDTO struct {
	ID           int     `json:"id"`
	MediaType    string  `json:"media_type"`
	Title        string  `json:"title"`
	Name         string  `json:"name"`
	Character    string  `json:"character"`
	Job          string  `json:"job"`
	ReleaseDate  string  `json:"release_date"`
	FirstAirDate string  `json:"first_air_date"`
	PosterPath   string  `json:"poster_path"`
	VoteCount    int     `json:"vote_count"`
	VoteAverage  float64 `json:"vote_average"`
	GenreIDs     []int   `json:"genre_ids"`
	Popularity   float64 `json:"popularity"`
	EpisodeCount int     `json:"episode_count"`
	Adult        bool    `json:"adult"`
}

// date returns the release date, a series' first, empty when unknown.
func (p personCreditDTO) date() string {
	if p.ReleaseDate != "" {
		return p.ReleaseDate
	}
	return p.FirstAirDate
}

// out reports whether the title was released by today and is not adult.
func (p personCreditDTO) out(today string) bool {
	date := p.date()
	return date != "" && date <= today && !p.Adult
}

// guest reports whether the credit is for a single episode of a series.
func (p personCreditDTO) guest() bool {
	return p.MediaType == model.MediaTV && p.EpisodeCount == 1
}

// toModel converts the credit DTO to the shared credit type, preferring the
// movie title and release date but falling back to television fields. The
// genres map turns genre ids into names, skipping ids it does not know.
func (p personCreditDTO) toModel(genres map[int]string) model.Credit {
	title := p.Title
	if title == "" {
		title = p.Name
	}
	var names []string
	for _, id := range p.GenreIDs {
		if name, ok := genres[id]; ok {
			names = append(names, name)
		}
	}
	return model.Credit{
		TMDBID:    p.ID,
		Kind:      p.MediaType,
		Title:     title,
		Year:      parseYear(p.date()),
		Character: p.Character,
		Job:       p.Job,
		Votes:     p.VoteCount,
		Episodes:  p.EpisodeCount,
		Rating:    p.VoteAverage,
		Genres:    names,
		PosterURL: imageURL("w342", p.PosterPath),
	}
}

// selfAppearance reports credits where the person appears as themselves:
// talk shows, documentaries, award footage. They read as noise next to roles.
func (p personCreditDTO) selfAppearance() bool {
	c := strings.ToLower(strings.TrimSpace(p.Character))
	return c == "self" || strings.HasPrefix(c, "self ") || strings.HasPrefix(c, "self,") ||
		strings.HasPrefix(c, "self (") || strings.HasPrefix(c, "self -") ||
		c == "himself" || c == "herself" || c == "themselves" ||
		strings.Contains(c, "archive footage") || strings.Contains(c, "(archival)")
}

// imageURL builds a TMDB image CDN link for the given size and path, or an
// empty string when the path is absent.
func imageURL(size, path string) string {
	if path == "" {
		return ""
	}
	return imageBaseURL + size + path
}

// parseYear extracts the leading four-digit year from a date string.
func parseYear(date string) int {
	if len(date) < 4 {
		return 0
	}
	year, err := strconv.Atoi(date[:4])
	if err != nil {
		return 0
	}
	return year
}
