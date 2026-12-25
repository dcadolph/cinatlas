package taste

import (
	"fmt"
	"slices"
	"testing"
)

func TestParse(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Query        string
		WantGenres   []int
		WantExcludes []int
		WantKeywords []string
		WantSort     string
	}{ // Test 0: Empty query yields the most-voted baseline.
		{Query: "", WantSort: sortVoted},
		// Test 1: Feel-good animals adventure blends genres, keywords, exclusion.
		{
			Query:        "a feel-good movie with animals that go on an adventure",
			WantGenres:   []int{genreComedy, genreAdventure},
			WantExcludes: []int{genreHorror},
			WantKeywords: []string{"animal", "feel-good"},
			WantSort:     sortVoted,
		},
		// Test 2: Blended tone stacks both genres.
		{
			Query:      "something scary but also funny",
			WantGenres: []int{genreHorror, genreComedy},
		},
		// Test 3: Quality words raise the floors and switch the sort.
		{Query: "the most acclaimed masterpiece", WantSort: sortRated},
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := Parse(test.Query)
			for _, g := range test.WantGenres {
				if !slices.Contains(got.Genres, g) {
					t.Errorf("genre %d missing from %v", g, got.Genres)
				}
			}
			for _, g := range test.WantExcludes {
				if !slices.Contains(got.ExcludeGenres, g) {
					t.Errorf("exclude %d missing from %v", g, got.ExcludeGenres)
				}
			}
			for _, k := range test.WantKeywords {
				if !slices.Contains(got.Keywords, k) {
					t.Errorf("keyword %q missing from %v", k, got.Keywords)
				}
			}
			if test.WantSort != "" && got.Sort != test.WantSort {
				t.Errorf("sort = %q, want %q", got.Sort, test.WantSort)
			}
			if got.MinVotes < baselineVotes {
				t.Errorf("min votes = %d, want >= %d", got.MinVotes, baselineVotes)
			}
		})
	}
}

func TestParseExcludesDropFromGenres(t *testing.T) {
	t.Parallel()
	// A family request excludes horror; horror must never be in the include set.
	got := Parse("a scary family horror movie")
	if slices.Contains(got.Genres, genreHorror) && slices.Contains(got.ExcludeGenres, genreHorror) {
		t.Errorf("horror is both included and excluded: %v / %v", got.Genres, got.ExcludeGenres)
	}
}

// TestParseSexualityThemes checks sexuality and identity queries map plainly
// instead of being sanitized away.
func TestParseSexualityThemes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Query        string
		WantKeywords []string
	}{{ // Test 0: Cheating maps to the affair cluster.
		Query: "movies about cheating", WantKeywords: []string{"affair", "adultery", "infidelity"},
	}, { // Test 1: Lesbian stories resolve directly.
		Query: "a lesbian love story", WantKeywords: []string{"lesbian", "lgbt"},
	}, { // Test 2: Queer blends with other rules untouched.
		Query: "queer coming of age", WantKeywords: []string{"gay", "lgbt", "coming-of-age"},
	}, { // Test 3: Nudity is a legitimate theme filter.
		Query: "films with nudity", WantKeywords: []string{"nudity"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := Parse(test.Query)
			for _, k := range test.WantKeywords {
				if !slices.Contains(got.Keywords, k) {
					t.Errorf("keyword %q missing from %v", k, got.Keywords)
				}
			}
		})
	}
}

// TestParseReadings checks years, refusals, plurals, and names that only look
// like an era.
func TestParseReadings(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Query        string
		WantFrom     int
		WantTo       int
		WantGenres   []int
		WantExcludes []int
	}{ // Test 0: Both ends at once ask for no years.
		{Query: "a modern classic"},
		// Tests 1 to 3: A name is not an era.
		{Query: "something set in New York"},
		{Query: "new zealand adventure", WantGenres: []int{genreAdventure}},
		{Query: "old man and the sea"},
		// Tests 4 and 5: The plain words still are.
		{Query: "new action", WantFrom: 2018, WantGenres: []int{genreAction}},
		{Query: "old westerns", WantTo: 1979, WantGenres: []int{genreWestern}},
		// Tests 6 to 11: Decades, alone, together, and in words.
		{Query: "80s and 90s action", WantFrom: 1980, WantTo: 1999, WantGenres: []int{genreAction}},
		{Query: "1980s action", WantFrom: 1980, WantTo: 1989, WantGenres: []int{genreAction}},
		{Query: "90's comedy", WantFrom: 1990, WantTo: 1999, WantGenres: []int{genreComedy}},
		{Query: "2010s romance", WantFrom: 2010, WantTo: 2019, WantGenres: []int{genreRomance}},
		{Query: "classic noir from the fifties", WantFrom: 1950, WantTo: 1959, WantGenres: []int{genreMystery}},
		{Query: "2000s thrillers", WantFrom: 2000, WantTo: 2009, WantGenres: []int{genreThriller}},
		// Test 12: An age is not a decade.
		{Query: "a woman in her 30s"},
		// Tests 13 to 16: What is refused is left out, not asked for.
		{Query: "funny but not scary", WantGenres: []int{genreComedy}, WantExcludes: []int{genreHorror}},
		{Query: "a mystery that isn't too scary", WantGenres: []int{genreMystery}, WantExcludes: []int{genreHorror}},
		{Query: "comedies with no romance", WantGenres: []int{genreComedy}, WantExcludes: []int{genreRomance}},
		{Query: "not sad"},
		// Test 17: Animation is asked for.
		{Query: "animated kids movie", WantGenres: []int{genreAnimation, genreFamily}, WantExcludes: []int{genreHorror}},
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := Parse(test.Query)
			if got.YearFrom != test.WantFrom || got.YearTo != test.WantTo {
				t.Errorf("%q years = %d to %d, want %d to %d", test.Query, got.YearFrom, got.YearTo, test.WantFrom, test.WantTo)
			}
			if !slices.Equal(got.Genres, test.WantGenres) {
				t.Errorf("%q genres = %v, want %v", test.Query, got.Genres, test.WantGenres)
			}
			if !slices.Equal(got.ExcludeGenres, test.WantExcludes) {
				t.Errorf("%q excludes = %v, want %v", test.Query, got.ExcludeGenres, test.WantExcludes)
			}
		})
	}
}
