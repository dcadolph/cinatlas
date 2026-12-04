package model

import (
	"fmt"
	"reflect"
	"testing"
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
