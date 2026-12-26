package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// testNester answers every nesting lookup alike.
type testNester struct {
	// nest is the answer.
	nest wikidata.Nest
	// err fails every lookup.
	err error
}

// Nest returns the canned answer.
func (n testNester) Nest(context.Context, []string) (wikidata.Nest, error) {
	return n.nest, n.err
}

// vendetta is V for Vendetta's places as the sources list them.
func vendetta() []model.Location {
	london := []string{"London", "UK"}
	return []model.Location{
		{Name: "Trafalgar Square", Item: "Trafalgar", Within: london},
		{Name: "Stahnsdorf", Item: "Stahnsdorf", Town: true},
		{Name: "Pinewood Studios", Item: "Pinewood", Within: []string{"UK"}},
		{Name: "United Kingdom", Item: "UK", Wide: true},
		{Name: "Strand", Item: "Strand", Within: london},
		{Name: "Berlin", Item: "Berlin", City: true, Town: true},
		{Name: "London", Item: "London", City: true, Within: []string{"UK"}},
		{Name: "Potsdam", Item: "Potsdam", City: true},
	}
}

// TestFilmedNames checks which places lead, and which are left out.
func TestFilmedNames(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Places     []model.Location
		WantResult []string
	}{{ // Test 0: Cities, towns, loose spots, then spots in a named city.
		Places: vendetta(),
		WantResult: []string{"London", "Berlin", "Potsdam", "Stahnsdorf", "Pinewood Studios",
			"Trafalgar Square", "Strand"},
	}, { // Test 1: Nothing known of the places keeps their order, wide ones last.
		Places:     []model.Location{{Name: "Canada", Wide: true}, {Name: "B"}, {Name: "A"}, {Name: "B"}},
		WantResult: []string{"B", "A", "Canada"},
	}, { // Test 2: An unconfirmed place gives way to a confirmed one.
		Places:     []model.Location{{Name: "New York City", Unconfirmed: true}, {Name: "Vancouver"}},
		WantResult: []string{"Vancouver"},
	}, { // Test 3: Only an unconfirmed place.
		Places:     []model.Location{{Name: "New York City", Unconfirmed: true}},
		WantResult: []string{"New York City"},
	}, { // Test 4: The country that paid.
		Places:     []model.Location{{Name: "Germany", Source: "country", Wide: true}},
		WantResult: []string{},
	}, { // Test 5: The article's places lead as it names them, then two sources, then one.
		Places: []model.Location{{Name: "San Diego", City: true}, {Name: "Rome", City: true, Seconded: true},
			{Name: "Portsmouth", City: true, Article: 90}, {Name: "Shepperton Studios", Article: 12}},
		WantResult: []string{"Shepperton Studios", "Portsmouth", "Rome", "San Diego"},
	}, { // Test 6: A city counts as named where a spot in it is, and stands ahead of it.
		Places: []model.Location{{Name: "Brooklyn", Item: "B", Within: []string{"NY"}, Article: 80},
			{Name: "New York City", Item: "NY", City: true}, {Name: "Chatham", Article: 5}},
		WantResult: []string{"Chatham", "New York City", "Brooklyn"},
	}, { // Test 7: A country the article names stays behind its other places.
		Places: []model.Location{{Name: "Germany", Wide: true, Article: 3}, {Name: "Zwickau", Article: 40},
			{Name: "Kraków", City: true}},
		WantResult: []string{"Zwickau", "Germany", "Kraków"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, filmedNames(&model.Movie{Locations: test.Places})); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestGroupPlaces checks each place sits under the smallest one that holds it
// and that no place is lost.
func TestGroupPlaces(t *testing.T) {
	t.Parallel()
	var show func(groups []*placeGroup) string
	show = func(groups []*placeGroup) string {
		out := ""
		for _, g := range groups {
			out += g.Name
			if len(g.Inside) > 0 {
				out += "(" + show(g.Inside) + ")"
			}
			out += ";"
		}
		return out
	}
	tests := []struct {
		Places     []model.Location
		WantResult string
	}{{ // Test 0: Streets in a city in a country.
		Places: vendetta(),
		WantResult: "United Kingdom(London(Trafalgar Square;Strand;);Pinewood Studios;);" +
			"Stahnsdorf;Berlin;Potsdam;",
	}, { // Test 1: Two places recorded as inside each other stay apart.
		Places: []model.Location{{Name: "A", Item: "A", Within: []string{"B"}},
			{Name: "B", Item: "B", Within: []string{"A"}}},
		WantResult: "A;B;",
	}, { // Test 2: One item listed twice shows twice.
		Places:     []model.Location{{Name: "A", Item: "A"}, {Name: "A too", Item: "A"}, {Name: "C"}},
		WantResult: "A;A too;C;",
	}, { // Test 3: Nothing.
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, show(groupPlaces(test.Places))); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestLeadFirst checks the page lists places as the verdict names them and
// keeps the ones the verdict leaves out.
func TestLeadFirst(t *testing.T) {
	t.Parallel()
	var got []string
	for _, l := range leadFirst(&model.Movie{Locations: vendetta()}) {
		got = append(got, l.Name)
	}
	want := []string{"London", "Berlin", "Potsdam", "Stahnsdorf", "Pinewood Studios",
		"Trafalgar Square", "Strand", "United Kingdom"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// TestTitleVerdict checks the line under a title.
func TestTitleVerdict(t *testing.T) {
	t.Parallel()
	vancouver, newYork := model.Location{Name: "Vancouver"}, model.Location{Name: "New York"}
	tests := []struct {
		Movie      model.Movie
		WantResult verdict
	}{{ // Test 0: A stand-in marked to lead.
		Movie: model.Movie{Locations: vendetta(),
			StandIns: []model.StandIn{{Shot: vancouver, Played: newYork, Leads: true}}},
		WantResult: verdict{Story: "New York", Shot: "Vancouver"},
	}, { // Test 1: No stand-in.
		Movie:      model.Movie{Locations: vendetta()},
		WantResult: verdict{Shot: "London, Berlin, Potsdam, and 4 more places", Weak: true},
	}, { // Test 2: A proven stand-in that is not marked never leads.
		Movie: model.Movie{Locations: vendetta(),
			StandIns: []model.StandIn{{Shot: vancouver, Played: newYork}}},
		WantResult: verdict{Shot: "London, Berlin, Potsdam, and 4 more places", Weak: true},
	}, { // Test 3: Only the marked one of two leads.
		Movie: model.Movie{Locations: vendetta(), StandIns: []model.StandIn{
			{Shot: model.Location{Name: "Lake Michigan"}, Played: model.Location{Name: "Caribbean Sea"}},
			{Shot: vancouver, Played: newYork, Leads: true}}},
		WantResult: verdict{Story: "New York", Shot: "Vancouver"},
	}, { // Test 4: A place two sources record is claimed outright.
		Movie:      model.Movie{Locations: []model.Location{{Name: "Madrid"}, {Name: "Rome", Seconded: true}}},
		WantResult: verdict{Shot: "Rome and Madrid"},
	}, { // Test 5: An unconfirmed place is not claimed.
		Movie: model.Movie{Locations: []model.Location{{Name: "New York", Unconfirmed: true}}},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, titleVerdict(&test.Movie)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestNestPlaces checks the lookup marks a title's own copy of its places,
// and that a failed one is reported and leaves them flat.
func TestNestPlaces(t *testing.T) {
	t.Parallel()
	nest := wikidata.Nest{Within: map[string][]string{"Q2": {"Q1"}}, Cities: map[string]bool{"Q1": true}}
	tests := []struct {
		Nester     PlaceNester
		WantShort  bool
		WantWithin []string
	}{{ // Test 0: Found.
		Nester: testNester{nest: nest}, WantWithin: []string{"Q1"},
	}, { // Test 1: The source is down.
		Nester: testNester{err: errors.New("down")}, WantShort: true,
	}, { // Test 2: No source.
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			server := newTestServer(t)
			server.UsePlaceNester(test.Nester)
			shared := []model.Location{{Name: "London", Item: "Q1"}, {Name: "Strand", Item: "Q2"}}
			m := &model.Movie{Locations: shared}
			if got := server.nestPlaces(t.Context(), m); got != test.WantShort {
				t.Errorf("short = %v, want %v", got, test.WantShort)
			}
			if diff := cmp.Diff(test.WantWithin, m.Locations[1].Within); diff != "" {
				t.Errorf("within mismatch (-want +got):\n%s", diff)
			}
			if shared[1].Within != nil || shared[0].City {
				t.Error("the shared places were changed")
			}
		})
	}
}

// TestEachService checks the plans of one service show once, with the ones
// that cost nothing extra first.
func TestEachService(t *testing.T) {
	t.Parallel()
	got := eachService([]model.Availability{
		{Provider: "Apple TV", Kinds: []string{"rent", "buy"}},
		{Provider: "Netflix", Kinds: []string{"stream"}},
		{Provider: "Netflix Standard with Ads", Kinds: []string{"ads"}},
		{Provider: "Hulu", Kinds: []string{"stream"}},
	})
	want := []model.Availability{
		{Provider: "Netflix", Kinds: []string{"stream", "ads"}},
		{Provider: "Hulu", Kinds: []string{"stream"}},
		{Provider: "Apple TV", Kinds: []string{"rent", "buy"}},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// fixedAtlas is fakeAtlas with its own filming places.
type fixedAtlas struct {
	fakeAtlas
	// places are every title's filming places.
	places []model.Location
}

// Locate returns the fixed places.
func (a fixedAtlas) Locate(context.Context, string) (*locate.Located, error) {
	return &locate.Located{Filming: a.places}, nil
}

// TestTitlePageNotKept checks a title page whose places could not be grouped
// is not stored.
func TestTitlePageNotKept(t *testing.T) {
	t.Parallel()
	server := newTestServer(t)
	server.UsePlaceNester(testNester{err: errors.New("down")})
	places := []model.Location{{Name: "A", Item: "Q1"}, {Name: "B", Item: "Q2"}}
	server.locator = fixedAtlas{places: places}
	rec := get(t, server.Routes(), "/movie/1-heat", "Safari")
	if got := rec.Header().Get("Cache-Control"); rec.Code != http.StatusOK || got != "no-store" {
		t.Errorf("status %d, cache %q, want 200 and no-store", rec.Code, got)
	}
}
