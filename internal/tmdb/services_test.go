package tmdb

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/cinatlas/internal/model"
)

// TestGroupServices checks providers fold into one service per family, named
// and pictured well, ordered by prominence, with stores left out.
func TestGroupServices(t *testing.T) {
	t.Parallel()
	logo := imageBaseURL + "w92"
	us := func(id int, name, path string, rank int) serviceProviderDTO {
		return serviceProviderDTO{ID: id, Name: name, LogoPath: path, Priorities: map[string]int{"US": rank}}
	}
	tests := []struct {
		In         []serviceProviderDTO
		WantResult []model.Service
	}{{ // Test 0: A service sold only as channels and tiers is named by the
		// most prominent one, cut to the service's own words.
		In: []serviceProviderDTO{
			us(1, "Peacock Premium Plus", "/pp.jpg", 30),
			us(2, "Peacock Premium", "/p.jpg", 22),
		},
		WantResult: []model.Service{{Name: "Peacock", LogoURL: logo + "/p.jpg"}},
	}, { // Test 1: A provider that is the service itself names it, even when
		// a channel of it is more prominent.
		In: []serviceProviderDTO{
			us(1, "Starz Amazon Channel", "/sa.jpg", 94),
			us(2, "Starz", "/s.jpg", 168),
		},
		WantResult: []model.Service{{Name: "Starz", LogoURL: logo + "/s.jpg"}},
	}, { // Test 2: Names that differ only in spacing are one service.
		In: []serviceProviderDTO{
			us(1, "Acorn TV", "/a.jpg", 60),
			us(2, "AcornTV", "/b.jpg", 92),
		},
		WantResult: []model.Service{{Name: "Acorn TV", LogoURL: logo + "/a.jpg"}},
	}, { // Test 3: Stores and placeholders are left out.
		In: []serviceProviderDTO{
			us(1, "Apple TV Store", "/s.jpg", 13),
			us(2, "Amazon Video", "/v.jpg", 12),
			us(3, "JustWatch TV Free", "/j.jpg", 11),
			us(4, "Hulu", "/h.jpg", 10),
		},
		WantResult: []model.Service{{Name: "Hulu", LogoURL: logo + "/h.jpg"}},
	}, { // Test 4: Order is by prominence, then name; a provider listed for
		// both films and series counts once; blank names are dropped.
		In: []serviceProviderDTO{
			us(1, "Zeta", "", 5),
			us(2, "alpha", "", 5),
			us(3, "Netflix", "/n.jpg", 3),
			us(3, "Netflix", "/n.jpg", 3),
			us(4, "  ", "", 1),
			{ID: 5, Name: "Elsewhere", Priority: 4, Priorities: map[string]int{"GB": 1}},
		},
		WantResult: []model.Service{
			{Name: "Netflix", LogoURL: logo + "/n.jpg"},
			{Name: "Elsewhere"},
			{Name: "alpha"},
			{Name: "Zeta"},
		},
	}, { // Test 5: No providers, no services.
		In: nil, WantResult: nil,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := groupServices("US", test.In)
			if diff := cmp.Diff(test.WantResult, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
