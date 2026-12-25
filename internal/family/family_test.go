package family

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// TestFit checks certification ceilings, hard veto triggers, unverified reporting,
// and soft veto penalties across members.
func TestFit(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantResult FitResult
		Profile    Profile
		Facts      FilmFacts
	}{{ // Test 0: No constraints hit, film passes clean.
		Profile: Profile{Members: []Member{{Name: "Sam", Ceiling: "PG"}}},
		Facts: FilmFacts{
			Certification: "G",
			Triggers:      map[string]Trigger{"animal-death": TriggerNo},
		},
		WantResult: FitResult{Passed: true},
	}, { // Test 1: Certification over one member's ceiling fails with a reason.
		Profile: Profile{Members: []Member{
			{Name: "Sam", Ceiling: "PG"},
			{Name: "Dad", Ceiling: "R"},
		}},
		Facts: FilmFacts{Certification: "PG-13"},
		WantResult: FitResult{
			Passed:   false,
			Failures: []string{"Fails Sam: rated PG-13, ceiling PG"},
		},
	}, { // Test 2: Hard veto flagged present fails.
		Profile: Profile{Members: []Member{{Name: "Sam", HardVetoes: []string{"animal-death"}}}},
		Facts: FilmFacts{
			Certification: "G",
			Triggers:      map[string]Trigger{"animal-death": TriggerYes},
		},
		WantResult: FitResult{
			Passed:   false,
			Failures: []string{"Fails Sam: animal-death"},
		},
	}, { // Test 3: Hard veto with no data passes but reports unverified once.
		Profile: Profile{Members: []Member{
			{Name: "Sam", HardVetoes: []string{"jump-scares"}},
			{Name: "Alex", HardVetoes: []string{"jump-scares"}},
		}},
		Facts: FilmFacts{Certification: "G"},
		WantResult: FitResult{
			Passed:     true,
			Unverified: []string{"No data: jump-scares"},
		},
	}, { // Test 4: Unknown certification with a ceiling reports unverified once.
		Profile: Profile{Members: []Member{
			{Name: "Sam", Ceiling: "PG"},
			{Name: "Alex", Ceiling: "G"},
		}},
		Facts: FilmFacts{},
		WantResult: FitResult{
			Passed:     true,
			Unverified: []string{"Certification unknown"},
		},
	}, { // Test 5: Soft veto genre hits accumulate as penalty without excluding.
		Profile: Profile{Members: []Member{
			{Name: "Sam", SoftVetoes: []string{"Musical"}},
			{Name: "Alex", SoftVetoes: []string{"musical", "Horror"}},
		}},
		Facts: FilmFacts{
			Certification: "G",
			Genres:        []string{"Musical", "Comedy"},
		},
		WantResult: FitResult{Passed: true, Penalty: 2},
	}, { // Test 6: Loose certification spellings normalize before comparison.
		Profile:    Profile{Members: []Member{{Name: "Sam", Ceiling: " pg13 "}}},
		Facts:      FilmFacts{Certification: "PG-13"},
		WantResult: FitResult{Passed: true},
	}, { // Test 7: An X, which NC-17 replaced, is over every lower ceiling.
		Profile:    Profile{Members: []Member{{Name: "Sam", Ceiling: "R"}}},
		Facts:      FilmFacts{Certification: "X"},
		WantResult: FitResult{Failures: []string{"Fails Sam: rated X, ceiling R"}},
	}, { // Test 8: The same trigger fails every member who vetoes it.
		Profile: Profile{Members: []Member{
			{Name: "Sam", HardVetoes: []string{"animal-death"}},
			{Name: "Alex", HardVetoes: []string{"animal-death"}},
		}},
		Facts: FilmFacts{
			Certification: "G",
			Triggers:      map[string]Trigger{"animal-death": TriggerYes},
		},
		WantResult: FitResult{
			Passed:   false,
			Failures: []string{"Fails Sam: animal-death", "Fails Alex: animal-death"},
		},
	}, { // Test 9: Favorites in the cast boost and are named, without touching penalty.
		Profile: Profile{Members: []Member{
			{Name: "Sam", Favorites: []Favorite{{ID: 31, Name: "Tom Hanks"}, {ID: 99, Name: "Absent"}}},
			{Name: "Alex", SoftVetoes: []string{"Comedy"}, Favorites: []Favorite{{ID: 31, Name: "Tom Hanks"}}},
		}},
		Facts: FilmFacts{Certification: "G", Genres: []string{"Comedy"}, Cast: []int{5, 31}},
		WantResult: FitResult{
			Passed:  true,
			Penalty: 1,
			Boost:   2,
			Favored: []string{"Tom Hanks for Sam", "Tom Hanks for Alex"},
		},
	}, { // Test 10: A favorite never rescues a film that fails a hard limit.
		Profile: Profile{Members: []Member{
			{Name: "Sam", Ceiling: "PG", Favorites: []Favorite{{ID: 31, Name: "Tom Hanks"}}},
		}},
		Facts: FilmFacts{Certification: "R", Cast: []int{31}},
		WantResult: FitResult{
			Passed:   false,
			Failures: []string{"Fails Sam: rated R, ceiling PG"},
			Boost:    1,
			Favored:  []string{"Tom Hanks for Sam"},
		},
	}, { // Test 11: No cast data means no boost.
		Profile:    Profile{Members: []Member{{Name: "Sam", Favorites: []Favorite{{ID: 31, Name: "Tom Hanks"}}}}},
		Facts:      FilmFacts{Certification: "G"},
		WantResult: FitResult{Passed: true},
	}, { // Test 12: Favorite directors and liked genres boost, listed after actors per member.
		Profile: Profile{Members: []Member{
			{
				Name:      "Sam",
				Favorites: []Favorite{{ID: 31, Name: "Tom Hanks"}},
				Directors: []Favorite{{ID: 50, Name: "Greta Gerwig"}, {ID: 51, Name: "Absent"}},
				Genres:    []string{"comedy", "Western"},
			},
			{Name: "Alex", Directors: []Favorite{{ID: 50, Name: "Greta Gerwig"}}},
		}},
		Facts: FilmFacts{
			Certification: "PG",
			Genres:        []string{"Comedy", "Drama"},
			Cast:          []int{31},
			Directors:     []int{50},
		},
		WantResult: FitResult{
			Passed:     true,
			Boost:      3,
			GenreBoost: 1,
			Favored: []string{
				"Tom Hanks for Sam", "Greta Gerwig (director) for Sam", "Comedy for Sam",
				"Greta Gerwig (director) for Alex",
			},
		},
	}, { // Test 13: One member's skip and another's liked genre both count.
		Profile: Profile{Members: []Member{
			{Name: "Sam", Genres: []string{"Horror"}},
			{Name: "Alex", SoftVetoes: []string{"Horror"}},
		}},
		Facts:      FilmFacts{Certification: "PG", Genres: []string{"Horror"}},
		WantResult: FitResult{Passed: true, Penalty: 1, GenreBoost: 1, Favored: []string{"Horror for Sam"}},
	}, { // Test 14: A favorite director only counts when directing, not acting.
		Profile: Profile{Members: []Member{
			{Name: "Sam", Directors: []Favorite{{ID: 60, Name: "Clint Eastwood"}}},
		}},
		Facts:      FilmFacts{Certification: "PG", Cast: []int{60}},
		WantResult: FitResult{Passed: true},
	}, { // Test 15: A failed content lookup reports one unchecked reason, not missing data.
		Profile: Profile{Members: []Member{
			{Name: "Sam", HardVetoes: []string{"animal-death", "jump-scares"}},
			{Name: "Alex", HardVetoes: []string{"animal-death"}},
		}},
		Facts:      FilmFacts{Certification: "PG", TriggersMissing: true},
		WantResult: FitResult{Passed: true, Unverified: []string{ContentUnchecked}},
	}, { // Test 16: A liked genre never rescues a film that fails a hard limit.
		Profile: Profile{Members: []Member{
			{Name: "Sam", Ceiling: "G", Genres: []string{"Animation"}},
		}},
		Facts: FilmFacts{Certification: "PG", Genres: []string{"Animation"}},
		WantResult: FitResult{
			Passed:     false,
			Failures:   []string{"Fails Sam: rated PG, ceiling G"},
			GenreBoost: 1,
			Favored:    []string{"Animation for Sam"},
		},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := Fit(test.Profile, test.Facts)
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestRank checks the ordering: penalty ascending, favorites descending, subscription
// hits descending, then popularity descending.
func TestRank(t *testing.T) {
	t.Parallel()
	tests := []struct {
		WantOrder []string
		In        []Ranked
	}{{ // Test 0: Lower penalty ranks first regardless of popularity.
		In: []Ranked{
			{Facts: FilmFacts{Title: "b", Popularity: 99}, Result: FitResult{Penalty: 1}},
			{Facts: FilmFacts{Title: "a", Popularity: 1}, Result: FitResult{Penalty: 0}},
		},
		WantOrder: []string{"a", "b"},
	}, { // Test 1: Equal penalty falls back to subscription hits.
		In: []Ranked{
			{Facts: FilmFacts{Title: "b", SubscriptionHits: 0}},
			{Facts: FilmFacts{Title: "a", SubscriptionHits: 2}},
		},
		WantOrder: []string{"a", "b"},
	}, { // Test 2: Equal penalty and hits fall back to popularity.
		In: []Ranked{
			{Facts: FilmFacts{Title: "b", Popularity: 5}},
			{Facts: FilmFacts{Title: "a", Popularity: 50}},
		},
		WantOrder: []string{"a", "b"},
	}, { // Test 3: A soft veto outranks any number of favorites.
		In: []Ranked{
			{Facts: FilmFacts{Title: "b", Popularity: 99, SubscriptionHits: 5}, Result: FitResult{Penalty: 1, Boost: 9}},
			{Facts: FilmFacts{Title: "a"}, Result: FitResult{Penalty: 0}},
		},
		WantOrder: []string{"a", "b"},
	}, { // Test 4: Among equal penalties, favorites outrank subscriptions and popularity.
		In: []Ranked{
			{Facts: FilmFacts{Title: "c", Popularity: 99, SubscriptionHits: 3}},
			{Facts: FilmFacts{Title: "a"}, Result: FitResult{Boost: 2}},
			{Facts: FilmFacts{Title: "b", Popularity: 99}, Result: FitResult{Boost: 1}},
		},
		WantOrder: []string{"a", "b", "c"},
	}, { // Test 5: One favorite person outranks any number of liked genres.
		In: []Ranked{
			{Facts: FilmFacts{Title: "b", Popularity: 99}, Result: FitResult{GenreBoost: 5}},
			{Facts: FilmFacts{Title: "a"}, Result: FitResult{Boost: 1}},
		},
		WantOrder: []string{"a", "b"},
	}, { // Test 6: Liked genres outrank subscriptions and popularity.
		In: []Ranked{
			{Facts: FilmFacts{Title: "b", Popularity: 99, SubscriptionHits: 3}},
			{Facts: FilmFacts{Title: "a"}, Result: FitResult{GenreBoost: 1}},
		},
		WantOrder: []string{"a", "b"},
	}, { // Test 7: A soft veto outranks liked genres.
		In: []Ranked{
			{Facts: FilmFacts{Title: "b"}, Result: FitResult{Penalty: 1, GenreBoost: 3}},
			{Facts: FilmFacts{Title: "a"}},
		},
		WantOrder: []string{"a", "b"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			Rank(test.In)
			got := make([]string, 0, len(test.In))
			for _, r := range test.In {
				got = append(got, r.Facts.Title)
			}
			if diff := cmp.Diff(test.WantOrder, got); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
