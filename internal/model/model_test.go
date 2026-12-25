package model

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestTagOwnership checks service matching, the tagged count, and that
// non-matching entries stay untagged.
func TestTagOwnership(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Services  []string
		In        []Availability
		WantOwned []bool
		WantCount int
	}{{ // Test 0: A service matches a provider word, case-insensitively.
		Services: []string{"PRIME", "hulu"},
		In: []Availability{
			{Provider: "Amazon Prime Video"},
			{Provider: "Hulu"},
			{Provider: "Netflix"},
		},
		WantOwned: []bool{true, true, false},
		WantCount: 2,
	}, { // Test 1: Blank tokens are ignored and match nothing.
		Services:  []string{"", "   "},
		In:        []Availability{{Provider: "Max"}},
		WantOwned: []bool{false},
		WantCount: 0,
	}, { // Test 2: No services tags nothing.
		Services:  nil,
		In:        []Availability{{Provider: "Max"}},
		WantOwned: []bool{false},
		WantCount: 0,
	}, { // Test 3: Max is not Cinemax.
		Services:  []string{"max"},
		In:        []Availability{{Provider: "HBO Max"}, {Provider: "Cinemax Amazon Channel"}},
		WantOwned: []bool{true, false},
		WantCount: 1,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			gotCount := TagOwnership(test.In, test.Services...)
			if gotCount != test.WantCount {
				t.Errorf("count = %d, want %d", gotCount, test.WantCount)
			}
			for i, want := range test.WantOwned {
				if test.In[i].Owned != want {
					t.Errorf("entry %d owned = %v, want %v", i, test.In[i].Owned, want)
				}
			}
		})
	}
}

// TestServiceMatches checks word-start, case-insensitive matching with "+"
// read as "plus".
func TestServiceMatches(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Provider   string
		Service    string
		WantResult bool
	}{{ // Test 0: A word inside the name matches.
		Provider: "Amazon Prime Video", Service: "prime", WantResult: true,
	}, { // Test 1: Case is ignored.
		Provider: "HBO Max", Service: "MAX", WantResult: true,
	}, { // Test 2: A match inside a word does not count.
		Provider: "Cinemax Amazon Channel", Service: "max", WantResult: false,
	}, { // Test 3: A later word-start occurrence still counts.
		Provider: "Cinemax Max Channel", Service: "max", WantResult: true,
	}, { // Test 4: A plus sign reads as the word plus.
		Provider: "Disney Plus", Service: "Disney+", WantResult: true,
	}, { // Test 5: And the other way around.
		Provider: "Paramount+ Amazon Channel", Service: "paramount plus", WantResult: true,
	}, { // Test 6: Multi-word services match across spaces.
		Provider: "Amazon Prime Video with Ads", Service: " prime   video ", WantResult: true,
	}, { // Test 7: A word prefix matches, as typing a short name expects.
		Provider: "Paramount Plus Premium", Service: "para", WantResult: true,
	}, { // Test 8: A blank service matches nothing.
		Provider: "Netflix", Service: "  ", WantResult: false,
	}, { // Test 9: A service longer than the name matches nothing.
		Provider: "Max", Service: "max original", WantResult: false,
	}, { // Test 10: Digits count as word characters.
		Provider: "Channel4", Service: "4", WantResult: false,
	}, { // Test 11: A channel sold in another store matches its own service.
		Provider: "Starz Apple TV Channel", Service: "Starz", WantResult: true,
	}, { // Test 12: But not the store it is sold in.
		Provider: "Starz Apple TV Channel", Service: "Apple TV", WantResult: false,
	}, { // Test 13: A provider name picked from the list matches its own tiers.
		Provider: "Peacock Premium Plus", Service: "Peacock", WantResult: true,
	}, { // Test 14: A provider name typed whole matches its plain service.
		Provider: "Paramount Plus", Service: "Paramount+ Amazon Channel", WantResult: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := ServiceMatches(test.Provider, test.Service); got != test.WantResult {
				t.Errorf("ServiceMatches(%q, %q) = %v, want %v",
					test.Provider, test.Service, got, test.WantResult)
			}
		})
	}
}

// TestServiceFamily checks channel and tier suffixes come off a provider
// name, as many as it carries, and nothing else does.
func TestServiceFamily(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         string
		WantResult string
	}{{ // Test 0: A plain service is only normalized.
		In: "Disney+", WantResult: "disney plus",
	}, { // Test 1: An Amazon channel names its own service.
		In: "Paramount+ Amazon Channel", WantResult: "paramount plus",
	}, { // Test 2: The longer tier wins over the shorter one.
		In: "Peacock Premium Plus", WantResult: "peacock",
	}, { // Test 3: Stacked suffixes all come off.
		In: "Peacock Premium Plus Amazon Channel", WantResult: "peacock",
	}, { // Test 4: An ad tier folds into its service.
		In: "Netflix Standard with Ads", WantResult: "netflix",
	}, { // Test 5: Odd case and spacing are normalized first.
		In: " ALLBLK  Amazon channel ", WantResult: "allblk",
	}, { // Test 6: A suffix inside the name stays.
		In: "Premium Movies Hub", WantResult: "premium movies hub",
	}, { // Test 7: A name that is only a suffix is kept whole.
		In: "Premium", WantResult: "premium",
	}, { // Test 8: Blank stays blank.
		In: "  ", WantResult: "",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := ServiceFamily(test.In); got != test.WantResult {
				t.Errorf("ServiceFamily(%q) = %q, want %q", test.In, got, test.WantResult)
			}
		})
	}
}

// TestSortAvailability checks kind ordering then provider name, best access
// for the viewer first.
func TestSortAvailability(t *testing.T) {
	t.Parallel()
	in := []Availability{
		{Provider: "Apple TV", Kinds: []string{AccessBuy}},
		{Provider: "Netflix", Kinds: []string{AccessStream}},
		{Provider: "Tubi", Kinds: []string{AccessFree}},
		{Provider: "Amazon Video", Kinds: []string{AccessRent, AccessBuy}},
		{Provider: "Max", Kinds: []string{AccessStream}},
	}
	SortAvailability(in)
	want := []Availability{
		{Provider: "Max", Kinds: []string{AccessStream}},
		{Provider: "Netflix", Kinds: []string{AccessStream}},
		{Provider: "Tubi", Kinds: []string{AccessFree}},
		{Provider: "Amazon Video", Kinds: []string{AccessRent, AccessBuy}},
		{Provider: "Apple TV", Kinds: []string{AccessBuy}},
	}
	if !reflect.DeepEqual(want, in) {
		t.Errorf("SortAvailability\n got %+v\nwant %+v", in, want)
	}
}

// TestFoldAdTiers checks that an ad tier folds into its service and that
// look-alike names stay apart.
func TestFoldAdTiers(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         []Availability
		WantResult []Availability
	}{{ // Test 0: An ad tier folds into the service it belongs to.
		In: []Availability{
			{Provider: "Netflix", Kinds: []string{AccessStream}},
			{Provider: "Netflix Standard with Ads", Kinds: []string{AccessStream}},
			{Provider: "Hulu", Kinds: []string{AccessStream}},
		},
		WantResult: []Availability{
			{Provider: "Netflix", Kinds: []string{AccessStream}},
			{Provider: "Hulu", Kinds: []string{AccessStream}},
		},
	}, { // Test 1: A kind only the ad tier had moves to the service.
		In: []Availability{
			{Provider: "Amazon Prime Video", Kinds: []string{AccessStream}},
			{Provider: "Amazon Prime Video with Ads", Kinds: []string{AccessAds}},
		},
		WantResult: []Availability{{Provider: "Amazon Prime Video", Kinds: []string{AccessStream, AccessAds}}},
	}, { // Test 2: A longer name that is not an ad tier stays.
		In: []Availability{
			{Provider: "Apple TV", Kinds: []string{AccessStream}},
			{Provider: "Apple TV Store", Kinds: []string{AccessRent}},
		},
		WantResult: []Availability{
			{Provider: "Apple TV", Kinds: []string{AccessStream}},
			{Provider: "Apple TV Store", Kinds: []string{AccessRent}},
		},
	}, { // Test 3: An ad tier with no listed base stays.
		In:         []Availability{{Provider: "Peacock Premium with Ads", Kinds: []string{AccessStream}}},
		WantResult: []Availability{{Provider: "Peacock Premium with Ads", Kinds: []string{AccessStream}}},
	}, { // Test 4: A name must match at a word, so "Max" never takes "Maxdome Ads".
		In: []Availability{
			{Provider: "Max", Kinds: []string{AccessStream}},
			{Provider: "Maxdome Ads", Kinds: []string{AccessStream}},
		},
		WantResult: []Availability{
			{Provider: "Max", Kinds: []string{AccessStream}},
			{Provider: "Maxdome Ads", Kinds: []string{AccessStream}},
		},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := FoldAdTiers(test.In)
			if !reflect.DeepEqual(test.WantResult, got) {
				t.Errorf("FoldAdTiers\n got %+v\nwant %+v", got, test.WantResult)
			}
		})
	}
}

// TestTitlePaths checks films and series link to their own pages and globes.
func TestTitlePaths(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In        Movie
		WantPath  string
		WantGlobe string
	}{{ // Test 0: A film.
		In: Movie{TMDBID: 949, Title: "Heat"}, WantPath: "/movie/949-heat", WantGlobe: "/globe?id=949",
	}, { // Test 1: A series.
		In: Movie{TMDBID: 1396, Media: MediaTV}, WantPath: "/tv/1396", WantGlobe: "/globe?tv=1396",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := test.In.Path(); got != test.WantPath {
				t.Errorf("Path = %q, want %q", got, test.WantPath)
			}
			if got := test.In.GlobePath(); got != test.WantGlobe {
				t.Errorf("GlobePath = %q, want %q", got, test.WantGlobe)
			}
		})
	}
}

// TestYearSpan checks the years a title covers read right for films and for
// series running, finished, and finished in their first year.
func TestYearSpan(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         Movie
		WantResult string
	}{{ // Test 0: A film shows its year.
		In: Movie{Year: 1995}, WantResult: "1995",
	}, { // Test 1: No year shows nothing.
		In: Movie{Media: MediaTV, Series: &Series{Status: "Ended", EndYear: 2013}}, WantResult: "",
	}, { // Test 2: A finished series shows its run.
		In: Movie{Year: 2008, Media: MediaTV, Series: &Series{Status: "Ended", EndYear: 2013}}, WantResult: "2008–2013",
	}, { // Test 3: A running series is open-ended.
		In: Movie{Year: 2019, Media: MediaTV, Series: &Series{Status: "Returning Series"}}, WantResult: "2019–",
	}, { // Test 4: A series that ended in its first year shows one year.
		In: Movie{Year: 2020, Media: MediaTV, Series: &Series{Status: "Canceled", EndYear: 2020}}, WantResult: "2020",
	}, { // Test 5: A finished series with no end date shows its start.
		In: Movie{Year: 2001, Media: MediaTV, Series: &Series{Status: "Ended"}}, WantResult: "2001",
	}, { // Test 6: A series from a list, without series facts, shows its start.
		In: Movie{Year: 2015, Media: MediaTV}, WantResult: "2015",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := test.In.YearSpan(); got != test.WantResult {
				t.Errorf("YearSpan = %q, want %q", got, test.WantResult)
			}
		})
	}
}

// TestCreditPath checks credits link to film or series pages, and nowhere
// without an id or a known medium.
func TestCreditPath(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         Credit
		WantResult string
	}{{ // Test 0: A film credit.
		In: Credit{TMDBID: 1, Kind: "movie", Title: "Heat"}, WantResult: "/movie/1-heat",
	}, { // Test 1: A series credit.
		In: Credit{TMDBID: 2, Kind: MediaTV}, WantResult: "/tv/2",
	}, { // Test 2: No id.
		In: Credit{Kind: "movie"}, WantResult: "",
	}, { // Test 3: Unknown medium.
		In: Credit{TMDBID: 3}, WantResult: "",
	}, { // Test 4: An accent keeps its letter.
		In: Credit{TMDBID: 2, Kind: "movie", Title: "Něžné vlny"}, WantResult: "/movie/2-nezne-vlny",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := test.In.Path(); got != test.WantResult {
				t.Errorf("Path = %q, want %q", got, test.WantResult)
			}
		})
	}
}

// TestLibraryService checks which providers count as free with a library card.
func TestLibraryService(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Provider   string
		WantResult bool
	}{{ // Test 0: Kanopy counts.
		Provider: "Kanopy", WantResult: true,
	}, { // Test 1: Hoopla counts, case ignored.
		Provider: "hoopla", WantResult: true,
	}, { // Test 2: A paid service does not.
		Provider: "Netflix", WantResult: false,
	}, { // Test 3: A blank name does not.
		Provider: "", WantResult: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := LibraryService(test.Provider); got != test.WantResult {
				t.Errorf("LibraryService(%q) = %v, want %v", test.Provider, got, test.WantResult)
			}
		})
	}
}

// TestKindLabel checks kind joining and the library card wording.
func TestKindLabel(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantResult string
		In         Availability
	}{{ // Test 0: Kinds join with a dot.
		In: Availability{Kinds: []string{AccessRent, AccessBuy}}, WantResult: "rent · buy",
	}, { // Test 1: A library service names the card on its free kind.
		In:         Availability{Kinds: []string{AccessFree}, Library: true},
		WantResult: "free with a library card",
	}, { // Test 2: A library flag leaves other kinds alone.
		In:         Availability{Kinds: []string{AccessStream, AccessFree}, Library: true},
		WantResult: "stream · free with a library card",
	}, { // Test 3: Free on an ordinary service stays plain.
		In: Availability{Kinds: []string{AccessFree}}, WantResult: "free",
	}, { // Test 4: No kinds yields an empty label.
		In: Availability{}, WantResult: "",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := test.In.KindLabel(); got != test.WantResult {
				t.Errorf("KindLabel() = %q, want %q", got, test.WantResult)
			}
		})
	}
}

// TestCreditRoleFor checks which role leads under a credit for each kind of
// person.
func TestCreditRoleFor(t *testing.T) {
	t.Parallel()
	both := Credit{Character: "Walter White", Job: "Director, Producer"}
	tests := []struct {
		WantResult string
		KnownFor   string
		In         Credit
	}{{ // Test 0: An actor's character leads.
		In: both, KnownFor: "Acting", WantResult: "Walter White",
	}, { // Test 1: A director's job leads.
		In: both, KnownFor: "Directing", WantResult: "Director, Producer",
	}, { // Test 2: An unknown department leads with the job.
		In: both, KnownFor: "", WantResult: "Director, Producer",
	}, { // Test 3: An actor with only a crew job shows the job.
		In: Credit{Job: "Producer"}, KnownFor: "Acting", WantResult: "Producer",
	}, { // Test 4: A director with only a character shows the character.
		In: Credit{Character: "Himself"}, KnownFor: "Directing", WantResult: "Himself",
	}, { // Test 5: No role yields an empty string.
		In: Credit{}, KnownFor: "Acting", WantResult: "",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := test.In.RoleFor(test.KnownFor); got != test.WantResult {
				t.Errorf("RoleFor(%q) = %q, want %q", test.KnownFor, got, test.WantResult)
			}
		})
	}
}

// TestDisguises checks a title's stand-ins group by the place they played.
func TestDisguises(t *testing.T) {
	t.Parallel()
	stand := func(shot, played string) StandIn {
		return StandIn{Shot: Location{Name: shot}, Played: Location{Name: played}}
	}
	aspen, belfast, coast := stand("Park City", "Aspen"), stand("Dublin", "Belfast"), stand("Breckenridge", "Aspen")
	tests := []struct {
		In         []StandIn
		WantResult []Disguise
	}{{  // Test 0: Nothing proven.
	}, { // Test 1: Two places played Aspen and one played Belfast.
		In: []StandIn{aspen, belfast, coast},
		WantResult: []Disguise{
			{Story: "Aspen", Shots: []StandIn{aspen, coast}}, {Story: "Belfast", Shots: []StandIn{belfast}},
		},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, Movie{StandIns: test.In}.Disguises()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestMovieLink checks a title links to its page here unless TMDB lacks it.
func TestMovieLink(t *testing.T) {
	t.Parallel()
	const imdbURL = "https://www.imdb.com/title/tt0113277/"
	tests := []struct {
		Name       string
		In         Movie
		WantResult string
	}{{ // Test 0: A film TMDB has.
		Name: "film", In: Movie{TMDBID: 949, Title: "Heat", IMDBID: "tt0113277", IMDBURL: imdbURL},
		WantResult: "/movie/949-heat",
	}, { // Test 1: A series TMDB has.
		Name: "series", In: Movie{TMDBID: 1396, Title: "Breaking Bad", Media: MediaTV},
		WantResult: "/tv/1396-breaking-bad",
	}, { // Test 2: A title not looked up yet.
		Name: "not looked up", In: Movie{Title: "Heat", IMDBID: "tt0113277", IMDBURL: imdbURL},
		WantResult: "/movie?imdb=tt0113277",
	}, { // Test 3: A title TMDB lacks.
		Name: "unlisted", In: Movie{Title: "Heat", IMDBID: "tt0113277", IMDBURL: imdbURL, Unlisted: true},
		WantResult: "",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("%d_%s", testNum, test.Name), func(t *testing.T) {
			t.Parallel()
			if got := test.In.Link(); got != test.WantResult {
				t.Errorf("Link() = %q, want %q", got, test.WantResult)
			}
		})
	}
}

// TestFoldAdTiersOrder checks two ad tiers of one service always add their
// kinds in the order listed.
func TestFoldAdTiersOrder(t *testing.T) {
	t.Parallel()
	for range 100 {
		got := FoldAdTiers([]Availability{
			{Provider: "Peacock", Kinds: []string{AccessStream}},
			{Provider: "Peacock Premium with Ads", Kinds: []string{AccessAds}},
			{Provider: "Peacock Basic with Ads", Kinds: []string{AccessRent}},
		})
		want := []Availability{{Provider: "Peacock", Kinds: []string{AccessStream, AccessAds, AccessRent}}}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Fatalf("mismatch (-want +got):\n%s", diff)
		}
	}
}
