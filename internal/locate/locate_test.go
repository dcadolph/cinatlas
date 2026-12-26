package locate

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/cinatlas/internal/httpcache"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/tmdb"
	"github.com/dcadolph/cinatlas/internal/wikidata"
	"github.com/dcadolph/cinatlas/internal/wikipedia"
)

// fixedResolver returns a canned Wikidata result.
func fixedResolver(result *wikidata.Result) wikidata.Resolver {
	return wikidata.ResolverFunc(func(_ context.Context, _ string) (*wikidata.Result, error) {
		return result, nil
	})
}

// fixedSections returns canned Wikipedia locations.
func fixedSections(locs []model.Location, err error) wikipedia.SectionLocator {
	return wikipedia.SectionLocatorFunc(func(_ context.Context, _ string) (*wikipedia.Filming, error) {
		return wikipedia.NewFilming(locs, ""), err
	})
}

// fixedShotIn returns canned shot-in category places.
func fixedShotIn(locs []model.Location, err error) wikipedia.CategoryLocator {
	return wikipedia.CategoryLocatorFunc(func(_ context.Context, _ string) ([]model.Location, error) {
		return locs, err
	})
}

// fixedCompanies reports the given items as companies.
func fixedCompanies(items map[string]bool, err error) CompanyFinder {
	return CompanyFinderFunc(func(_ context.Context, _ []string) (map[string]bool, error) {
		return items, err
	})
}

// fixedPlaces returns canned reverse-lookup films.
func fixedPlaces(films []wikidata.Film) wikidata.PlaceSearcher {
	return wikidata.PlaceSearcherFunc(func(_ context.Context, _ string) ([]wikidata.Film, error) {
		return films, nil
	})
}

// fixedDoubles returns canned stand-in pairings.
func fixedDoubles(stands []wikidata.Stand) wikidata.DoublesFinder {
	return wikidata.DoublesFinderFunc(func(_ context.Context, _ string, _ bool) ([]wikidata.Stand, error) {
		return stands, nil
	})
}

// mapFinder resolves IMDB ids from a fixed map, erroring on unknown ids.
type mapFinder map[string]model.Movie

// FindByIMDB returns the mapped movie or an error for unknown ids.
func (m mapFinder) FindByIMDB(_ context.Context, imdbID string) (*model.Movie, error) {
	movie, ok := m[imdbID]
	if !ok {
		return nil, fmt.Errorf("find %s: %w", imdbID, tmdb.ErrNotFound)
	}
	return &movie, nil
}

// TestLocateMerges checks that mined places upgrade unresolved names, new
// names append, and resolved pins sort first.
func TestLocateMerges(t *testing.T) {
	t.Parallel()
	svc := New(
		fixedResolver(&wikidata.Result{
			Filming: []model.Location{
				model.UnresolvedLocation("Chicago", "wikidata"),
				model.ResolvedLocation("Los Angeles", "wikidata", 34.05, -118.24),
			},
			SetIn:        []model.Location{model.ResolvedLocation("Los Angeles", "wikidata", 34.05, -118.24)},
			ArticleTitle: "Heat_(1995_film)",
		}),
		fixedPlaces(nil),
		fixedDoubles(nil),
		fixedSections([]model.Location{
			model.ResolvedLocation("Chicago", "wikipedia", 41.88, -87.63),
			model.ResolvedLocation("Venice, Los Angeles", "wikipedia", 33.985, -118.47),
		}, nil),
		fixedShotIn(nil, nil),
		fixedCompanies(nil, nil),
		mapFinder{},
	)
	got, err := svc.Locate(context.Background(), "tt0113277")
	if err != nil {
		t.Fatalf("Locate: %v", err)
	}
	want := &Located{
		Filming: []model.Location{
			model.ResolvedLocation("Chicago", "wikipedia", 41.88, -87.63),
			model.ResolvedLocation("Los Angeles", "wikidata", 34.05, -118.24),
			model.ResolvedLocation("Venice, Los Angeles", "wikipedia", 33.985, -118.47),
		},
		SetIn: []model.Location{model.ResolvedLocation("Los Angeles", "wikidata", 34.05, -118.24)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Locate\n got %+v\nwant %+v", got, want)
	}
}

// TestLocateDropsCompanies checks that mined links Wikidata calls companies,
// such as an effects house, are dropped, and that a failed check keeps them.
func TestLocateDropsCompanies(t *testing.T) {
	t.Parallel()
	framestore := model.ResolvedLocation("Framestore", "wikipedia", 51.51, -0.13)
	framestore.Item = "Q1165638"
	berkshire := model.ResolvedLocation("Berkshire", "wikipedia", 51.45, -1.08)
	berkshire.Item = "Q23220"
	tests := []struct {
		Companies  map[string]bool
		CheckErr   error
		WantResult []model.Location
	}{{ // Test 0: The company goes and the place stays.
		Companies:  map[string]bool{"Q1165638": true},
		WantResult: []model.Location{berkshire},
	}, { // Test 1: A failed check keeps every link.
		CheckErr:   errors.New("wikidata down"),
		WantResult: []model.Location{framestore, berkshire},
	}, { // Test 2: No companies among the links.
		Companies:  map[string]bool{},
		WantResult: []model.Location{framestore, berkshire},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			svc := New(
				fixedResolver(&wikidata.Result{ArticleTitle: "Avengers:_Doomsday"}),
				fixedPlaces(nil),
				fixedDoubles(nil),
				fixedSections([]model.Location{framestore, berkshire}, nil),
				fixedShotIn(nil, nil),
				fixedCompanies(test.Companies, test.CheckErr),
				mapFinder{},
			)
			got, err := svc.Locate(context.Background(), "tt21357150")
			if err != nil {
				t.Fatalf("Locate: %v", err)
			}
			if diff := cmp.Diff(test.WantResult, got.Filming); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestLocateCountryFallback checks countries fill in when nothing else exists.
func TestLocateCountryFallback(t *testing.T) {
	t.Parallel()
	svc := New(
		fixedResolver(&wikidata.Result{
			Countries: []model.Location{model.ResolvedLocation("United States", "country", 39.8, -98.5)},
		}),
		fixedPlaces(nil),
		fixedDoubles(nil),
		fixedSections(nil, nil),
		fixedShotIn(nil, nil),
		fixedCompanies(nil, nil),
		mapFinder{},
	)
	got, err := svc.Locate(context.Background(), "tt0000001")
	if err != nil {
		t.Fatalf("Locate: %v", err)
	}
	want := []model.Location{model.ResolvedLocation("United States", "country", 39.8, -98.5)}
	if !reflect.DeepEqual(got.Filming, want) {
		t.Errorf("Locate fallback\n got %+v\nwant %+v", got.Filming, want)
	}
}

// TestAt checks reverse search enrichment: TMDB hits upgrade, unknown ids fall
// back to Wikidata facts, order and the limit hold.
func TestAt(t *testing.T) {
	t.Parallel()
	svc := New(
		fixedResolver(&wikidata.Result{}),
		fixedPlaces([]wikidata.Film{
			{Title: "Heat", Year: 1995, IMDBID: "tt0113277", Place: "Los Angeles"},
			{Title: "Obscure Film", Year: 1962, IMDBID: "tt0000062", Place: "Los Angeles"},
			{Title: "Beyond Limit", Year: 2000, IMDBID: "tt0000063", Place: "Los Angeles", Unconfirmed: true},
		}),
		fixedDoubles(nil),
		fixedSections(nil, nil),
		fixedShotIn(nil, nil),
		fixedCompanies(nil, nil),
		mapFinder{
			"tt0113277": {
				TMDBID: 1, IMDBID: "tt0113277", Title: "Heat", Year: 1995,
				PosterURL: "https://image.tmdb.org/t/p/w342/heat.jpg",
				IMDBURL:   "https://www.imdb.com/title/tt0113277/",
			},
		},
	)
	got, err := svc.At(context.Background(), "Los Angeles", AtQuery{Limit: 2})
	if err != nil {
		t.Fatalf("At: %v", err)
	}
	if got.Total != 3 {
		t.Errorf("At total = %d, want 3", got.Total)
	}
	if got.Confirmed != 2 {
		t.Errorf("At confirmed = %d, want 2", got.Confirmed)
	}
	if wantDecades := []int{2000, 1990, 1960}; !reflect.DeepEqual(got.Decades, wantDecades) {
		t.Errorf("At decades = %v, want %v", got.Decades, wantDecades)
	}
	want := []model.Movie{
		{
			TMDBID: 1, IMDBID: "tt0113277", Title: "Heat", Year: 1995,
			PosterURL: "https://image.tmdb.org/t/p/w342/heat.jpg",
			IMDBURL:   "https://www.imdb.com/title/tt0113277/",
		},
		{
			Title: "Obscure Film", Year: 1962, IMDBID: "tt0000062",
			IMDBURL: "https://www.imdb.com/title/tt0000062/", Unlisted: true,
		},
	}
	if !reflect.DeepEqual(got.Movies, want) {
		t.Errorf("At\n got %+v\nwant %+v", got.Movies, want)
	}
}

// TestAtSortsAndFilters checks orderings and the decade filter over titles.
func TestAtSortsAndFilters(t *testing.T) {
	t.Parallel()
	newSvc := func() *Service {
		return New(
			fixedResolver(&wikidata.Result{}),
			fixedPlaces([]wikidata.Film{
				{Title: "Heat", Year: 1995, IMDBID: "tt1"},
				{Title: "Obscure Film", Year: 1962, IMDBID: "tt2"},
				{Title: "Beyond Limit", Year: 2000, IMDBID: "tt3"},
			}),
			fixedDoubles(nil),
			fixedSections(nil, nil),
			fixedShotIn(nil, nil),
			fixedCompanies(nil, nil),
			mapFinder{},
		)
	}
	titles := func(movies []model.Movie) []string {
		out := make([]string, 0, len(movies))
		for _, m := range movies {
			out = append(out, m.Title)
		}
		return out
	}
	tests := []struct {
		Query      AtQuery
		WantTitles []string
		WantTotal  int
	}{{ // Test 0: A to Z.
		Query:      AtQuery{Limit: 9, Sort: SortAZ},
		WantTitles: []string{"Beyond Limit", "Heat", "Obscure Film"}, WantTotal: 3,
	}, { // Test 1: Oldest first.
		Query:      AtQuery{Limit: 9, Sort: SortOld},
		WantTitles: []string{"Obscure Film", "Heat", "Beyond Limit"}, WantTotal: 3,
	}, { // Test 2: Newest first.
		Query:      AtQuery{Limit: 9, Sort: SortNew},
		WantTitles: []string{"Beyond Limit", "Heat", "Obscure Film"}, WantTotal: 3,
	}, { // Test 3: Decade filter keeps the nineties.
		Query:      AtQuery{Limit: 9, Decade: 1990},
		WantTitles: []string{"Heat"}, WantTotal: 1,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got, err := newSvc().At(context.Background(), "Los Angeles", test.Query)
			if err != nil {
				t.Fatalf("At: %v", err)
			}
			if got.Total != test.WantTotal {
				t.Errorf("total = %d, want %d", got.Total, test.WantTotal)
			}
			if !reflect.DeepEqual(titles(got.Movies), test.WantTitles) {
				t.Errorf("titles = %v, want %v", titles(got.Movies), test.WantTitles)
			}
		})
	}
}

// TestLocateToleratesMiningFailure checks a Wikipedia error never blocks the
// structured answer, and that the answer says it is partial when either
// Wikipedia source failed.
func TestLocateToleratesMiningFailure(t *testing.T) {
	t.Parallel()
	down := errors.New("api down")
	tests := []struct {
		SectionsErr error
		ShotInErr   error
		WantPartial bool
	}{{ // Test 0: Both sources answer.
		SectionsErr: nil, ShotInErr: nil, WantPartial: false,
	}, { // Test 1: Section mining fails.
		SectionsErr: down, ShotInErr: nil, WantPartial: true,
	}, { // Test 2: Shot-in categories fail.
		SectionsErr: nil, ShotInErr: down, WantPartial: true,
	}, { // Test 3: Both fail.
		SectionsErr: down, ShotInErr: down, WantPartial: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			svc := New(
				fixedResolver(&wikidata.Result{
					Filming:      []model.Location{model.ResolvedLocation("Los Angeles", "wikidata", 34.05, -118.24)},
					ArticleTitle: "Heat_(1995_film)",
				}),
				fixedPlaces(nil),
				fixedDoubles(nil),
				fixedSections(nil, test.SectionsErr),
				fixedShotIn(nil, test.ShotInErr),
				fixedCompanies(nil, nil),
				mapFinder{},
			)
			got, err := svc.Locate(context.Background(), "tt0113277")
			if err != nil {
				t.Fatalf("Locate: %v", err)
			}
			if len(got.Filming) != 1 || got.Filming[0].Name != "Los Angeles" {
				t.Errorf("Locate filming = %+v, want the wikidata pin", got.Filming)
			}
			if got.Partial != test.WantPartial {
				t.Errorf("Partial = %v, want %v", got.Partial, test.WantPartial)
			}
		})
	}
}

// wideLoc returns a resolved place marked wide.
func wideLoc(name string, lat, lon float64) model.Location {
	loc := model.ResolvedLocation(name, "wikipedia", lat, lon)
	loc.Wide = true
	return loc
}

func TestLocateShotIn(t *testing.T) {
	t.Parallel()
	griffith := model.ResolvedLocation("Griffith Observatory", "wikidata", 34.118, -118.300)
	la := model.ResolvedLocation("Los Angeles", "wikipedia", 34.05, -118.24)
	london := model.ResolvedLocation("London", "wikipedia", 51.507, -0.128)
	california := wideLoc("California", 37.0, -120.0)
	romania := wideLoc("Romania", 46.0, 25.0)
	usa := model.ResolvedLocation("United States", "country", 39.8, -98.5)
	usa.Wide = true
	seconded := model.ResolvedLocation("London", "wikidata", 51.5, -0.12)
	seconded.Seconded = true
	tests := []struct {
		WantResult []model.Location
		Known      []model.Location
		Shot       []model.Location
	}{{ // Test 0: A city with no known place nearby joins after the known ones.
		Known:      []model.Location{griffith},
		Shot:       []model.Location{london},
		WantResult: []model.Location{griffith, london},
	}, { // Test 1: A city within reach of a known place adds nothing.
		Known:      []model.Location{griffith},
		Shot:       []model.Location{la},
		WantResult: []model.Location{griffith},
	}, { // Test 2: A wide place adds nothing once a spot is known.
		Known:      []model.Location{griffith},
		Shot:       []model.Location{california},
		WantResult: []model.Location{griffith},
	}, { // Test 3: Cities fill an empty film, and wide places then stay out.
		Shot:       []model.Location{california, la},
		WantResult: []model.Location{la},
	}, { // Test 4: With no spot anywhere, a wide place stands in for the production country.
		Shot:       []model.Location{romania},
		WantResult: []model.Location{romania},
	}, { // Test 5: Nothing from the categories leaves the production country.
		WantResult: []model.Location{usa},
	}, { // Test 6: A name already known is not added twice.
		Known:      []model.Location{model.ResolvedLocation("London", "wikidata", 51.5, -0.12)},
		Shot:       []model.Location{london},
		WantResult: []model.Location{seconded},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			svc := New(
				fixedResolver(&wikidata.Result{
					Filming:      test.Known,
					Countries:    []model.Location{usa},
					ArticleTitle: "Some_Film",
				}),
				fixedPlaces(nil),
				fixedDoubles(nil),
				fixedSections(nil, nil),
				fixedShotIn(test.Shot, nil),
				fixedCompanies(nil, nil),
				mapFinder{},
			)
			got, err := svc.Locate(context.Background(), "tt0000001")
			if err != nil {
				t.Fatalf("Locate: %v", err)
			}
			if diff := cmp.Diff(test.WantResult, got.Filming, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestWithoutDropped checks that dropped places leave the filming list, that a place only set there moves to the settings once, and
// that a wrong place does not.
func TestWithoutDropped(t *testing.T) {
	t.Parallel()
	la := model.ResolvedLocation("Los Angeles", "wikidata", 34.05, -118.24)
	toronto := model.ResolvedLocation("Toronto", "wikidata", 43.65, -79.38)
	base := &Located{
		Filming: []model.Location{la, toronto},
		SetIn:   []model.Location{model.UnresolvedLocation("Los Angeles", "wikidata")},
	}
	tests := []struct {
		Drops     []wikidata.Dropped
		WantFilm  []string
		WantSetIn []string
	}{{ // Test 0: A set-only place moves to the settings.
		Drops:     []wikidata.Dropped{{Label: "Toronto", Why: wikidata.DropSet}},
		WantFilm:  []string{"Los Angeles"},
		WantSetIn: []string{"Los Angeles", "Toronto"},
	}, { // Test 1: A set-only place already among the settings is not added twice.
		Drops:     []wikidata.Dropped{{Label: "los angeles", Why: wikidata.DropSet}},
		WantFilm:  []string{"Toronto"},
		WantSetIn: []string{"Los Angeles"},
	}, { // Test 2: A wrong place leaves and goes nowhere.
		Drops:     []wikidata.Dropped{{Label: "Toronto", Why: wikidata.DropWrong}},
		WantFilm:  []string{"Los Angeles"},
		WantSetIn: []string{"Los Angeles"},
	}, { // Test 3: Nothing dropped changes nothing.
		WantFilm:  []string{"Los Angeles", "Toronto"},
		WantSetIn: []string{"Los Angeles"},
	}}
	names := func(locs []model.Location) []string {
		var out []string
		for _, l := range locs {
			out = append(out, l.Name)
		}
		return out
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := WithoutDropped(base, test.Drops)
			if diff := cmp.Diff(test.WantFilm, names(got.Filming)); diff != "" {
				t.Errorf("filming mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantSetIn, names(got.SetIn)); diff != "" {
				t.Errorf("settings mismatch (-want +got):\n%s", diff)
			}
			if len(base.Filming) != 2 || len(base.SetIn) != 1 {
				t.Errorf("the original changed: %+v", base)
			}
		})
	}
}

// TestConfirmed checks that unconfirmed places leave the filming list and the
// stand-ins shot at them, and that a title with none comes back as it was.
func TestConfirmed(t *testing.T) {
	t.Parallel()
	la := model.ResolvedLocation("Los Angeles", "wikidata", 34.05, -118.24)
	toronto := model.ResolvedLocation("Toronto", "wikidata", 43.65, -79.38)
	base := Located{
		Filming: []model.Location{la, toronto},
	}
	tests := []struct {
		Unconfirmed []string
		WantFilm    []string
	}{{ // Test 0: An unconfirmed place leaves.
		Unconfirmed: []string{"Toronto"}, WantFilm: []string{"Los Angeles"},
	}, { // Test 1: An unconfirmed place leaves alone.
		Unconfirmed: []string{"Los Angeles"}, WantFilm: []string{"Toronto"},
	}, { // Test 2: Nothing unconfirmed changes nothing.
		WantFilm: []string{"Los Angeles", "Toronto"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			in := base
			in.Unconfirmed = test.Unconfirmed
			got := Confirmed(&in)
			var film []string
			for _, l := range got.Filming {
				film = append(film, l.Name)
			}
			if diff := cmp.Diff(test.WantFilm, film); diff != "" {
				t.Errorf("filming mismatch (-want +got):\n%s", diff)
			}
			if len(got.Unconfirmed) != 0 {
				t.Errorf("still unconfirmed: %v", got.Unconfirmed)
			}
		})
	}
	if Confirmed(nil) != nil {
		t.Error("Confirmed(nil) is not nil")
	}
}

// failFinder answers every lookup with its error.
type failFinder struct {
	// err is the answer.
	err error
}

// FindByIMDB returns the error.
func (f failFinder) FindByIMDB(context.Context, string) (*model.Movie, error) { return nil, f.err }

// TestEnrichHitUnlisted checks a title is called missing from TMDB only when
// TMDB answered that it is.
func TestEnrichHitUnlisted(t *testing.T) {
	t.Parallel()
	hit := wikidata.Film{Title: "Obscure Film", Year: 1962, IMDBID: "tt0000062"}
	tests := []struct {
		Name       string
		Err        error
		WantResult bool
	}{{ // Test 0: TMDB has no such title.
		Name: "unknown", Err: fmt.Errorf("find: %w", tmdb.ErrNotFound), WantResult: true,
	}, { // Test 1: The answer is not stored.
		Name: "not stored", Err: fmt.Errorf("find: %w", httpcache.ErrNotStored),
	}, { // Test 2: TMDB could not be reached.
		Name: "unreachable", Err: errors.New("connection refused"),
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("%d_%s", testNum, test.Name), func(t *testing.T) {
			t.Parallel()
			got := enrichHit(context.Background(), failFinder{err: test.Err}, slog.New(slog.DiscardHandler), hit)
			if got.Unlisted != test.WantResult {
				t.Errorf("Unlisted = %t, want %t", got.Unlisted, test.WantResult)
			}
			if got.Title != hit.Title || got.IMDBID != hit.IMDBID {
				t.Errorf("title = %+v, want the recorded facts", got)
			}
		})
	}
}

// TestEnrichOutOfTime checks every title keeps its recorded facts, and none is
// called missing from TMDB, when time runs out before it is asked about.
func TestEnrichOutOfTime(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	hits := make([]wikidata.Film, 10*findWorkers)
	for i := range hits {
		hits[i] = wikidata.Film{Title: fmt.Sprintf("Film %d", i), Year: 1962, IMDBID: fmt.Sprintf("tt%07d", i+1)}
	}
	for i, got := range Enrich(ctx, failFinder{err: context.Canceled}, hits) {
		if got.Title != hits[i].Title || got.IMDBID != hits[i].IMDBID || got.Unlisted {
			t.Errorf("title %d = %+v, want the recorded facts", i, got)
		}
	}
}

// TestAtTwins checks two titles that share a name and year are marked though
// they fall on different pages, and no other title is.
func TestAtTwins(t *testing.T) {
	t.Parallel()
	svc := New(fixedResolver(&wikidata.Result{}), fixedPlaces([]wikidata.Film{
		{Title: "David", Year: 2013, IMDBID: "tt1"},
		{Title: "Heat", Year: 1995, IMDBID: "tt2"},
		{Title: "Heat", Year: 1986, IMDBID: "tt3"},
		{Title: "Undated", IMDBID: "tt4"},
		{Title: "Undated", IMDBID: "tt5"},
		{Title: "david", Year: 2013, IMDBID: "tt6"},
	}), fixedDoubles(nil), fixedSections(nil, nil), fixedShotIn(nil, nil), fixedCompanies(nil, nil), mapFinder{})
	got := map[string]bool{}
	for _, offset := range []int{0, 3} {
		result, err := svc.At(t.Context(), "Chennai", AtQuery{Offset: offset, Limit: 3})
		if err != nil {
			t.Fatalf("At: %v", err)
		}
		for _, m := range result.Movies {
			if m.Twin {
				got[m.IMDBID] = true
			}
		}
	}
	if want := map[string]bool{"tt1": true, "tt6": true}; !reflect.DeepEqual(got, want) {
		t.Errorf("twins = %v, want %v", got, want)
	}
}

// TestLocateGrounds checks each place carries what backs it: the article's
// filming section, a second source, or neither.
func TestLocateGrounds(t *testing.T) {
	t.Parallel()
	place := func(name, source string) model.Location { return model.ResolvedLocation(name, source, 10, 10) }
	facts := &wikidata.Result{ArticleTitle: "A", Filming: []model.Location{
		place("San Diego", "wikidata"), place("Rome", "wikidata"), place("Marin", "wikidata"), place("Hull", "wikidata")}}
	sections := wikipedia.SectionLocatorFunc(func(context.Context, string) (*wikipedia.Filming, error) {
		return wikipedia.NewFilming([]model.Location{place("Marin", "wikipedia")}, "It was shot in [[Marin]] and in Hull."), nil
	})
	s := New(fixedResolver(facts), fixedPlaces(nil), fixedDoubles(nil), sections,
		fixedShotIn([]model.Location{place("Rome", CategorySource)}, nil),
		CompanyFinderFunc(func(context.Context, []string) (map[string]bool, error) { return nil, nil }), mapFinder{})
	got, err := s.Locate(t.Context(), "tt1")
	if err != nil {
		t.Fatal(err)
	}
	grounds := map[string]model.Grounds{}
	for _, l := range got.Filming {
		grounds[l.Name] = l.Grounds()
	}
	want := map[string]model.Grounds{"San Diego": model.GroundsOne, "Rome": model.GroundsTwo,
		"Marin": model.GroundsArticle, "Hull": model.GroundsArticle}
	if diff := cmp.Diff(want, grounds); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}
