package locate

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/cinatlas/internal/model"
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
	return wikipedia.SectionLocatorFunc(func(_ context.Context, _ string) ([]model.Location, error) {
		return locs, err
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
		return nil, errors.New("not found")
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
			IMDBURL: "https://www.imdb.com/title/tt0000062/",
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
		WantResult: []model.Location{model.ResolvedLocation("London", "wikidata", 51.5, -0.12)},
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

// TestWithoutDropped checks that dropped places leave the filming list and
// the stand-ins, that a place only set there moves to the settings once, and
// that a wrong place does not.
func TestWithoutDropped(t *testing.T) {
	t.Parallel()
	la := model.ResolvedLocation("Los Angeles", "wikidata", 34.05, -118.24)
	toronto := model.ResolvedLocation("Toronto", "wikidata", 43.65, -79.38)
	chicago := model.ResolvedLocation("Chicago", "wikidata", 41.88, -87.63)
	base := &Located{
		Filming:  []model.Location{la, toronto},
		SetIn:    []model.Location{model.UnresolvedLocation("Los Angeles", "wikidata")},
		StandIns: []model.StandIn{{Shot: toronto, Played: chicago, KM: 701}},
	}
	tests := []struct {
		Drops      []wikidata.Dropped
		WantFilm   []string
		WantSetIn  []string
		WantStands int
	}{{ // Test 0: A set-only place moves to the settings and takes its stand-in.
		Drops:     []wikidata.Dropped{{Label: "Toronto", Why: wikidata.DropSet}},
		WantFilm:  []string{"Los Angeles"},
		WantSetIn: []string{"Los Angeles", "Toronto"},
	}, { // Test 1: A set-only place already among the settings is not added twice.
		Drops:      []wikidata.Dropped{{Label: "los angeles", Why: wikidata.DropSet}},
		WantFilm:   []string{"Toronto"},
		WantSetIn:  []string{"Los Angeles"},
		WantStands: 1,
	}, { // Test 2: A setting its article says was shot elsewhere moves to the settings too.
		Drops:     []wikidata.Dropped{{Label: "Toronto", Why: wikidata.DropContrast}},
		WantFilm:  []string{"Los Angeles"},
		WantSetIn: []string{"Los Angeles", "Toronto"},
	}, { // Test 3: A wrong place leaves and goes nowhere.
		Drops:     []wikidata.Dropped{{Label: "Toronto", Why: wikidata.DropWrong}},
		WantFilm:  []string{"Los Angeles"},
		WantSetIn: []string{"Los Angeles"},
	}, { // Test 4: Nothing dropped changes nothing.
		WantFilm:   []string{"Los Angeles", "Toronto"},
		WantSetIn:  []string{"Los Angeles"},
		WantStands: 1,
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
			if len(got.StandIns) != test.WantStands {
				t.Errorf("stand-ins = %d, want %d", len(got.StandIns), test.WantStands)
			}
			if len(base.Filming) != 2 || len(base.SetIn) != 1 || len(base.StandIns) != 1 {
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
	chicago := model.ResolvedLocation("Chicago", "wikidata", 41.88, -87.63)
	base := Located{
		Filming:  []model.Location{la, toronto},
		StandIns: []model.StandIn{{Shot: toronto, Played: chicago, KM: 701}},
	}
	tests := []struct {
		Unconfirmed []string
		WantFilm    []string
		WantStands  int
	}{{ // Test 0: An unconfirmed place takes its stand-in with it.
		Unconfirmed: []string{"Toronto"}, WantFilm: []string{"Los Angeles"},
	}, { // Test 1: An unconfirmed place with no stand-in leaves alone.
		Unconfirmed: []string{"Los Angeles"}, WantFilm: []string{"Toronto"}, WantStands: 1,
	}, { // Test 2: Nothing unconfirmed changes nothing.
		WantFilm: []string{"Los Angeles", "Toronto"}, WantStands: 1,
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
			if len(got.StandIns) != test.WantStands {
				t.Errorf("kept %d stand-ins, want %d", len(got.StandIns), test.WantStands)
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

// TestEvidenceFirst checks stand-ins line up article first, then recorded,
// then unconfirmed, each group in its own order.
func TestEvidenceFirst(t *testing.T) {
	t.Parallel()
	prague := model.Location{Name: "Prague", Source: "wikipedia"}
	budapest := model.Location{Name: "Budapest", Source: "wikidata"}
	montreal := model.Location{Name: "Montreal", Source: "wikipedia"}
	paris := model.Location{Name: "Paris"}
	tests := []struct {
		In         *Located
		WantShots  []string
		WantLedArt bool
	}{{ // Test 0: The article's pair moves ahead of a recorded one.
		In: &Located{Filming: []model.Location{budapest, prague},
			StandIns: []model.StandIn{{Shot: budapest, Played: paris}, {Shot: prague, Played: paris}}},
		WantShots: []string{"Prague", "Budapest"}, WantLedArt: true,
	}, { // Test 1: An unconfirmed article pair falls behind a recorded one.
		In: &Located{Filming: []model.Location{prague, budapest}, Unconfirmed: []string{"Prague"},
			StandIns: []model.StandIn{{Shot: prague, Played: paris}, {Shot: budapest, Played: paris}}},
		WantShots: []string{"Budapest", "Prague"},
	}, { // Test 2: Two article pairs keep their order.
		In: &Located{Filming: []model.Location{montreal, prague},
			StandIns: []model.StandIn{{Shot: montreal, Played: paris}, {Shot: prague, Played: paris}}},
		WantShots: []string{"Montreal", "Prague"}, WantLedArt: true,
	}, { // Test 3: A lone recorded pair leads without article evidence.
		In: &Located{Filming: []model.Location{budapest},
			StandIns: []model.StandIn{{Shot: budapest, Played: paris}}},
		WantShots: []string{"Budapest"},
	}, { // Test 4: A lone unconfirmed article pair is not article led.
		In: &Located{Filming: []model.Location{prague}, Unconfirmed: []string{"prague"},
			StandIns: []model.StandIn{{Shot: prague, Played: paris}}},
		WantShots: []string{"Prague"},
	}, { // Test 5: No stand-ins.
		In: &Located{Filming: []model.Location{prague}},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			before := slices.Clone(test.In.StandIns)
			got := EvidenceFirst(test.In)
			var shots []string
			for _, st := range got.StandIns {
				shots = append(shots, st.Shot.Name)
			}
			if diff := cmp.Diff(test.WantShots, shots); diff != "" {
				t.Errorf("order mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(before, test.In.StandIns); diff != "" {
				t.Errorf("input changed (-want +got):\n%s", diff)
			}
			if got := ArticleLed(test.In); got != test.WantLedArt {
				t.Errorf("ArticleLed = %v, want %v", got, test.WantLedArt)
			}
		})
	}
	if EvidenceFirst(nil) != nil || ArticleLed(nil) {
		t.Error("nil located is not left alone")
	}
}
