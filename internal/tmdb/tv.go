package tmdb

import (
	"context"
	"net/url"
	"strconv"

	"github.com/dcadolph/cinatlas/internal/imdb"
	"github.com/dcadolph/cinatlas/internal/model"
)

// titlePath returns the API path of a film or, for model.MediaTV, a series.
func titlePath(media string, id int) string {
	if media == model.MediaTV {
		return "/tv/" + strconv.Itoa(id)
	}
	return "/movie/" + strconv.Itoa(id)
}

// Show returns full details for the series with the given id: creators,
// networks, season and episode counts, the cast billed across every season,
// the IMDB link, and where to watch it in the client's region. As with Movie,
// a failed availability fetch still returns the series, with WatchUnknown set.
func (c *HTTPClient) Show(ctx context.Context, id int) (*model.Movie, error) {
	type watchResult struct {
		// watch is the region's availability.
		watch model.Watch
		// err is the fetch error, nil on success.
		err error
	}
	watchCh := make(chan watchResult, 1)
	go func() {
		w, err := c.WatchProviders(ctx, model.MediaTV, id, "")
		watchCh <- watchResult{watch: w, err: err}
	}()
	var dto showDTO
	q := url.Values{
		"append_to_response":     {"aggregate_credits,external_ids,videos"},
		"include_video_language": {trailerLanguages},
	}
	if err := c.get(ctx, titlePath(model.MediaTV, id), q, &dto); err != nil {
		return nil, err
	}
	show := dto.toModel()
	show.Trailer = dto.Videos.trailer()
	show.IMDBURL = imdb.TitleURL(show.IMDBID)
	show.IMDBLocationsURL = imdb.LocationsURL(show.IMDBID)
	show.WatchRegion = c.region
	wr := <-watchCh
	if wr.err != nil {
		show.WatchUnknown = true
		return &show, nil
	}
	show.Availability, show.WatchURL = wr.watch.Availability, wr.watch.URL
	return &show, nil
}

// SearchShow finds series matching a free-text query, most relevant first.
func (c *HTTPClient) SearchShow(ctx context.Context, query string) ([]model.Movie, error) {
	var out struct {
		Results []showDTO `json:"results"`
	}
	if err := c.get(ctx, "/search/tv", url.Values{"query": {query}}, &out); err != nil {
		return nil, err
	}
	shows := make([]model.Movie, 0, len(out.Results))
	for _, r := range out.Results {
		shows = append(shows, r.toModel())
	}
	return shows, nil
}

// ShowRecommendations returns series TMDB recommends alongside the given one.
func (c *HTTPClient) ShowRecommendations(ctx context.Context, id int) ([]model.Movie, error) {
	var out struct {
		Results []showDTO `json:"results"`
	}
	if err := c.get(ctx, titlePath(model.MediaTV, id)+"/recommendations", nil, &out); err != nil {
		return nil, err
	}
	shows := make([]model.Movie, 0, len(out.Results))
	for _, r := range out.Results {
		shows = append(shows, r.toModel())
	}
	return shows, nil
}

// show converts a blended search hit for a series to the shared type.
func (m multiDTO) show() model.Movie {
	return model.Movie{
		TMDBID:      m.ID,
		Media:       model.MediaTV,
		Title:       m.Name,
		Year:        parseYear(m.FirstAirDate),
		ReleaseDate: m.FirstAirDate,
		PosterURL:   imageURL("w342", m.PosterPath),
		Votes:       m.VoteCount,
	}
}

// showDTO is the subset of the TMDB series payload cinatlas reads, from the
// details call and from list endpoints alike.
type showDTO struct {
	ID               int                 `json:"id"`
	Name             string              `json:"name"`
	FirstAirDate     string              `json:"first_air_date"`
	LastAirDate      string              `json:"last_air_date"`
	Status           string              `json:"status"`
	Overview         string              `json:"overview"`
	Tagline          string              `json:"tagline"`
	VoteAverage      float64             `json:"vote_average"`
	VoteCount        int                 `json:"vote_count"`
	Popularity       float64             `json:"popularity"`
	Seasons          int                 `json:"number_of_seasons"`
	Episodes         int                 `json:"number_of_episodes"`
	EpisodeRunTime   []int               `json:"episode_run_time"`
	Genres           []genreDTO          `json:"genres"`
	Networks         []namedDTO          `json:"networks"`
	CreatedBy        []creatorDTO        `json:"created_by"`
	PosterPath       string              `json:"poster_path"`
	BackdropPath     string              `json:"backdrop_path"`
	ExternalIDs      externalIDsDTO      `json:"external_ids"`
	AggregateCredits aggregateCreditsDTO `json:"aggregate_credits"`
	Videos           videosDTO           `json:"videos"`
}

// namedDTO is any TMDB entry read only for its name, such as a network.
type namedDTO struct {
	Name string `json:"name"`
}

// externalIDsDTO carries the identifiers TMDB maps a title to elsewhere.
type externalIDsDTO struct {
	IMDBID string `json:"imdb_id"`
}

// aggregateCreditsDTO is a series cast billed across every season.
type aggregateCreditsDTO struct {
	Cast []aggregateCastDTO `json:"cast"`
}

// creatorDTO is one credited creator of a series.
type creatorDTO struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// creators converts the credited creators to the shared person type.
func creators(list []creatorDTO) []model.Person {
	var people []model.Person
	for _, c := range list {
		if c.Name != "" {
			people = append(people, model.Person{TMDBID: c.ID, Name: c.Name})
		}
	}
	return people
}

// aggregateCastDTO is one cast member across a series, with each role played.
type aggregateCastDTO struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	ProfilePath string `json:"profile_path"`
	Roles       []struct {
		Character string `json:"character"`
	} `json:"roles"`
}

// toModel converts the DTO to the shared type, marked as a series.
func (s showDTO) toModel() model.Movie {
	genres := make([]string, 0, len(s.Genres))
	for _, g := range s.Genres {
		genres = append(genres, g.Name)
	}
	series := &model.Series{
		Seasons:  s.Seasons,
		Episodes: s.Episodes,
		Networks: names(s.Networks),
		Creators: creators(s.CreatedBy),
		Status:   s.Status,
	}
	if series.Ended() {
		series.EndYear = parseYear(s.LastAirDate)
	}
	runtime := 0
	if len(s.EpisodeRunTime) > 0 {
		runtime = s.EpisodeRunTime[0]
	}
	return model.Movie{
		TMDBID:      s.ID,
		Media:       model.MediaTV,
		Series:      series,
		IMDBID:      s.ExternalIDs.IMDBID,
		Title:       s.Name,
		Year:        parseYear(s.FirstAirDate),
		ReleaseDate: s.FirstAirDate,
		Overview:    s.Overview,
		Tagline:     s.Tagline,
		Runtime:     runtime,
		Rating:      s.VoteAverage,
		Votes:       s.VoteCount,
		Popularity:  s.Popularity,
		Genres:      genres,
		PosterURL:   imageURL("w342", s.PosterPath),
		BackdropURL: imageURL("w1280", s.BackdropPath),
		Cast:        s.AggregateCredits.castModels(),
	}
}

// castModels converts the series cast, naming each person's first role.
func (a aggregateCreditsDTO) castModels() []model.Person {
	if len(a.Cast) == 0 {
		return nil
	}
	people := make([]model.Person, 0, len(a.Cast))
	for _, m := range a.Cast {
		character := ""
		if len(m.Roles) > 0 {
			character = m.Roles[0].Character
		}
		people = append(people, model.Person{
			TMDBID:    m.ID,
			Name:      m.Name,
			Character: character,
			PhotoURL:  imageURL("w185", m.ProfilePath),
		})
	}
	return people
}

// names returns the non-empty names in order.
func names(list []namedDTO) []string {
	var out []string
	for _, n := range list {
		if n.Name != "" {
			out = append(out, n.Name)
		}
	}
	return out
}
