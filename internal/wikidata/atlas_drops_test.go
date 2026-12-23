package wikidata

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// feed folds rows into p as the named pull's answer, each row mapping a
// variable to its value. Values that start with Q are written as entity
// URIs.
func feed(t *testing.T, p *atlasPulls, pull string, in ...map[string]string) {
	t.Helper()
	i := slices.IndexFunc(atlasPullList(), func(a atlasPull) bool { return a.name == pull })
	if i < 0 {
		t.Fatalf("no pull named %q", pull)
	}
	for _, row := range in {
		out := sparqlRow{}
		for k, v := range row {
			if len(v) > 1 && v[0] == 'Q' {
				v = entityPrefix + v
			}
			out[k] = sparqlValue{Value: v}
		}
		atlasPullList()[i].add(p, out)
	}
}

// dropWorld is a small world for the drop rules. High School Musical (Q53)
// is set in Albuquerque (Q34) within New Mexico (Q1558) within the United
// States (Q30), and is recorded as filmed in Albuquerque, New Mexico, and
// Salt Lake City (Q23). Happy Feet (Q126) is animated and recorded as filmed
// in Antarctica (Q51). Set Only (Q77) has no article and is set and filmed in
// Rome (Q220). Heat (Q99) is filmed in Los Angeles (Q65) and set nowhere.
func dropWorld(t *testing.T) *atlasPulls {
	t.Helper()
	film := func(item, imdb, links, spot string) map[string]string {
		return map[string]string{"film": item, "imdb": imdb, "links": links, "spot": spot}
	}
	p := newAtlasPulls()
	feed(t, p, "films",
		film("Q53", "tt0475293", "40", "Q34"), film("Q53", "tt0475293", "40", "Q1558"),
		film("Q53", "tt0475293", "40", "Q23"), film("Q126", "tt0366548", "60", "Q51"),
		film("Q77", "tt7777777", "5", "Q220"), film("Q99", "tt0113277", "80", "Q65"),
	)
	feed(t, p, "film labels",
		map[string]string{"film": "Q53", "filmLabel": "High School Musical"},
		map[string]string{"film": "Q126", "filmLabel": "Happy Feet"},
		map[string]string{"film": "Q77", "filmLabel": "Set Only"},
		map[string]string{"film": "Q99", "filmLabel": "Heat"},
	)
	feed(t, p, "spot labels",
		map[string]string{"spot": "Q34", "spotLabel": "Albuquerque"},
		map[string]string{"spot": "Q1558", "spotLabel": "New Mexico"},
		map[string]string{"spot": "Q23", "spotLabel": "Salt Lake City"},
		map[string]string{"spot": "Q51", "spotLabel": "Antarctica"},
		map[string]string{"spot": "Q220", "spotLabel": "Rome"},
		map[string]string{"spot": "Q65", "spotLabel": "Los Angeles"},
	)
	feed(t, p, "ancestry",
		map[string]string{"spot": "Q34", "anc": "Q1558"}, map[string]string{"spot": "Q34", "anc": "Q30"},
		map[string]string{"spot": "Q1558", "anc": "Q30"}, map[string]string{"spot": "Q23", "anc": "Q30"},
		map[string]string{"spot": "Q65", "anc": "Q30"},
	)
	feed(t, p, "settings",
		map[string]string{"film": "Q53", "set": "Q34"}, map[string]string{"film": "Q126", "set": "Q51"},
		map[string]string{"film": "Q77", "set": "Q220"},
	)
	feed(t, p, "setting ancestry",
		map[string]string{"set": "Q34", "anc": "Q34"}, map[string]string{"set": "Q34", "anc": "Q1558"},
		map[string]string{"set": "Q34", "anc": "Q30"}, map[string]string{"set": "Q51", "anc": "Q51"},
		map[string]string{"set": "Q220", "anc": "Q220"},
	)
	feed(t, p, "articles",
		map[string]string{"film": "Q53", "article": "https://en.wikipedia.org/wiki/High_School_Musical"},
		map[string]string{"film": "Q126", "article": "https://en.wikipedia.org/wiki/Happy_Feet"},
		map[string]string{"film": "Q99", "article": "https://en.wikipedia.org/wiki/Heat_(1995_film)"},
	)
	feed(t, p, "spot articles",
		map[string]string{"spot": "Q34", "article": "https://en.wikipedia.org/wiki/Albuquerque,_New_Mexico"},
	)
	feed(t, p, "animated", map[string]string{"film": "Q126"})
	return p
}

// TestDecideDrops checks which places each rule leaves out, and what the
// article check was asked.
func TestDecideDrops(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Backer     func(claims []SetClaim) ([]SetVerdict, error)
		WantDrops  map[string]string
		WantClaims []SetClaim
	}{{ // Test 0: An article that backs nothing and names no filming place
		// keeps the doubtful places and drops the animated one.
		Backer: func(claims []SetClaim) ([]SetVerdict, error) {
			out := make([]SetVerdict, len(claims))
			for i := range out {
				out[i] = SetVerdict{Known: true}
			}
			return out, nil
		},
		WantDrops: map[string]string{"Q126|Q51": DropAnimated},
	}, { // Test 1: An article that backs the animated place keeps every place.
		Backer: func(claims []SetClaim) ([]SetVerdict, error) {
			out := make([]SetVerdict, len(claims))
			for i, c := range claims {
				out[i] = SetVerdict{Known: true, Backed: c.Label == "Antarctica"}
			}
			return out, nil
		},
		WantDrops: map[string]string{},
	}, { // Test 2: An article that could not be read keeps its places, except
		// an animated title's.
		Backer: func(claims []SetClaim) ([]SetVerdict, error) {
			return make([]SetVerdict, len(claims)), fmt.Errorf("read failed")
		},
		WantDrops: map[string]string{"Q126|Q51": DropAnimated},
	}, { // Test 3: With no backer, doubtful places stay and animated ones drop.
		WantDrops: map[string]string{"Q126|Q51": DropAnimated},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var asked []SetClaim
			a := NewAtlas(New())
			if test.Backer != nil {
				a.backer = BackerFunc(func(_ context.Context, claims []SetClaim) ([]SetVerdict, error) {
					asked = append(asked, claims...)
					out, err := test.Backer(claims)
					if err != nil {
						return nil, err
					}
					return out, nil
				})
			}
			got := a.decideDrops(t.Context(), dropWorld(t))
			if diff := cmp.Diff(test.WantDrops, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("drops mismatch (-want +got):\n%s", diff)
			}
			if test.Backer == nil {
				return
			}
			want := []SetClaim{
				{Article: "High School Musical", Place: "Albuquerque, New Mexico", Label: "Albuquerque"},
				{Article: "High School Musical", Label: "New Mexico"},
				{Article: "Happy Feet", Label: "Antarctica"},
			}
			if diff := cmp.Diff(want, asked); diff != "" {
				t.Errorf("claims mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// namedServer returns an atlas whose named-place lookups a fake query
// service answers from places, each title mapping to its item and the places
// it lies within, the item itself first.
func namedServer(t *testing.T, places map[string][]string) *Atlas {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		if !strings.Contains(r.Form.Get("query"), "FILTER EXISTS { ?item wdt:P625 [] . }") {
			t.Errorf("named-place lookup does not keep to places with coordinates")
		}
		var out sparqlResponse
		for title, within := range places {
			if !strings.Contains(r.Form.Get("query"), `"`+title+`"@en`) {
				continue
			}
			for _, anc := range within {
				out.Results.Bindings = append(out.Results.Bindings, map[string]sparqlValue{
					"title": {Value: title}, "name": {Value: title}, "item": {Value: entityPrefix + within[0]},
					"anc": {Value: entityPrefix + anc},
				})
			}
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(srv.Close)
	return NewAtlas(New(WithEndpoint(srv.URL)), WithAtlasPullClient(srv.Client()))
}

// TestDecideDropsSources checks that a doubtful place drops only when its
// article names filming places and none is the place, inside it, or around
// it, and the exemptions: a documentary, a confirmed animated place, an
// article in the title's own language, no article at all, and a
// live-action/animated title, which is checked as live action.
func TestDecideDropsSources(t *testing.T) {
	t.Parallel()
	elsewhere := func(c SetClaim) SetVerdict {
		return SetVerdict{Known: true, Named: []string{"Salt Lake City"}}
	}
	frenchArticle := func(t *testing.T, p *atlasPulls) {
		feed(t, p, "own articles", map[string]string{"film": "Q53", "article": "https://fr.wikipedia.org/wiki/HSM"})
	}
	tests := []struct {
		World      func(t *testing.T, p *atlasPulls)
		Verdict    func(c SetClaim) SetVerdict
		WantDrops  map[string]string
		WantClaims int
	}{{ // Test 0: Only a place elsewhere is named, so both doubtful places drop.
		Verdict:    elsewhere,
		WantDrops:  map[string]string{"Q53|Q34": DropSet, "Q53|Q1558": DropSet, "Q126|Q51": DropAnimated},
		WantClaims: 3,
	}, { // Test 1: A place named inside Albuquerque keeps it and New Mexico.
		Verdict: func(c SetClaim) SetVerdict {
			return SetVerdict{Known: true, Named: []string{"Old_Town_Albuquerque", "Salt Lake City"}}
		},
		WantDrops:  map[string]string{"Q126|Q51": DropAnimated},
		WantClaims: 3,
	}, { // Test 2: The country around both places keeps both, Albuquerque
		// though it is the setting itself.
		Verdict: func(c SetClaim) SetVerdict {
			return SetVerdict{Known: true, Named: []string{"United States"}}
		},
		WantDrops:  map[string]string{"Q126|Q51": DropAnimated},
		WantClaims: 3,
	}, { // Test 3: A state around Albuquerque keeps it, and New Mexico, which
		// is that state.
		Verdict: func(c SetClaim) SetVerdict {
			return SetVerdict{Known: true, Named: []string{"New Mexico", "Salt Lake City"}}
		},
		WantDrops:  map[string]string{"Q126|Q51": DropAnimated},
		WantClaims: 3,
	}, { // Test 4: A named title Wikidata cannot place is no evidence.
		Verdict: func(c SetClaim) SetVerdict {
			return SetVerdict{Known: true, Named: []string{"Nowhere Studios"}}
		},
		WantDrops:  map[string]string{"Q126|Q51": DropAnimated},
		WantClaims: 3,
	}, { // Test 5: A documentary skips the check.
		World: func(t *testing.T, p *atlasPulls) {
			feed(t, p, "nonfiction", map[string]string{"film": "Q53"})
		},
		Verdict:    elsewhere,
		WantDrops:  map[string]string{"Q126|Q51": DropAnimated},
		WantClaims: 1,
	}, { // Test 6: An animated title keeps a place its article confirms.
		Verdict: func(c SetClaim) SetVerdict {
			if c.Article == "Happy Feet" {
				return SetVerdict{Known: true, Backed: true}
			}
			return elsewhere(c)
		},
		WantDrops:  map[string]string{"Q53|Q34": DropSet, "Q53|Q1558": DropSet},
		WantClaims: 3,
	}, { // Test 7: An article in the title's own language is checked, and a
		// link to another Wikimedia site is not one.
		World: func(t *testing.T, p *atlasPulls) {
			feed(t, p, "own articles",
				map[string]string{"film": "Q77", "article": "https://it.wikiquote.org/wiki/Solo"},
				map[string]string{"film": "Q77", "article": "https://it.wikipedia.org/wiki/Solo_set"},
				map[string]string{"film": "Q53", "article": "https://fr.wikipedia.org/wiki/HSM"},
			)
		},
		Verdict: func(c SetClaim) SetVerdict {
			if c.Wiki == "it" && c.Article == "Solo set" {
				return SetVerdict{Known: true, Backed: true}
			}
			return elsewhere(c)
		},
		WantDrops: map[string]string{
			"Q53|Q34": DropSet, "Q53|Q1558": DropSet, "Q126|Q51": DropAnimated,
		},
		WantClaims: 6,
	}, { // Test 8: With no article, a place that only contains the setting and
		// the setting itself both stay, and an animated place drops.
		World: func(t *testing.T, p *atlasPulls) {
			feed(t, p, "films",
				map[string]string{"film": "Q78", "imdb": "tt7878787", "links": "3", "spot": "Q1558"},
				map[string]string{"film": "Q79", "imdb": "tt7979797", "links": "3", "spot": "Q51"},
			)
			feed(t, p, "settings", map[string]string{"film": "Q78", "set": "Q34"})
			feed(t, p, "animated", map[string]string{"film": "Q79"})
		},
		Verdict: func(c SetClaim) SetVerdict {
			return SetVerdict{Known: true, Backed: true}
		},
		WantDrops:  map[string]string{"Q79|Q51": DropAnimated},
		WantClaims: 3,
	}, { // Test 9: An unlinked name inside Albuquerque keeps it and New Mexico
		// despite a linked place elsewhere.
		Verdict: func(c SetClaim) SetVerdict {
			v := elsewhere(c)
			v.Mentioned = []string{"Old Town Albuquerque"}
			return v
		},
		WantDrops:  map[string]string{"Q126|Q51": DropAnimated},
		WantClaims: 3,
	}, { // Test 10: A station named for Albuquerque keeps it, while New Mexico,
		// which no name confirms, drops.
		Verdict: func(c SetClaim) SetVerdict {
			v := elsewhere(c)
			v.Mentioned = []string{"Albuquerque Station", "Nowhere Studios"}
			return v
		},
		WantDrops:  map[string]string{"Q53|Q1558": DropSet, "Q126|Q51": DropAnimated},
		WantClaims: 3,
	}, { // Test 11: The own-language article confirms Albuquerque, though the
		// English one names only places elsewhere. New Mexico drops.
		World: frenchArticle,
		Verdict: func(c SetClaim) SetVerdict {
			if c.Wiki == "fr" && c.Label == "Albuquerque" {
				return SetVerdict{Known: true, Backed: true}
			}
			return elsewhere(c)
		},
		WantDrops:  map[string]string{"Q53|Q1558": DropSet, "Q126|Q51": DropAnimated},
		WantClaims: 5,
	}, { // Test 12: An own-language article that cannot be read keeps both.
		World: frenchArticle,
		Verdict: func(c SetClaim) SetVerdict {
			if c.Wiki == "fr" {
				return SetVerdict{}
			}
			return elsewhere(c)
		},
		WantDrops:  map[string]string{"Q126|Q51": DropAnimated},
		WantClaims: 5,
	}, { // Test 13: An own-language article with no filming place says nothing,
		// so the English one decides.
		World: frenchArticle,
		Verdict: func(c SetClaim) SetVerdict {
			if c.Wiki == "fr" {
				return SetVerdict{Known: true}
			}
			return elsewhere(c)
		},
		WantDrops:  map[string]string{"Q53|Q34": DropSet, "Q53|Q1558": DropSet, "Q126|Q51": DropAnimated},
		WantClaims: 5,
	}, { // Test 14: A loose name in the own-language article keeps both, with
		// no other place named there.
		World: frenchArticle,
		Verdict: func(c SetClaim) SetVerdict {
			if c.Wiki == "fr" {
				return SetVerdict{Known: true, Mentioned: []string{"Old Town Albuquerque"}}
			}
			return elsewhere(c)
		},
		WantDrops:  map[string]string{"Q126|Q51": DropAnimated},
		WantClaims: 5,
	}, { // Test 15: With the own-language pull failed, no set-only place drops.
		World:      func(_ *testing.T, p *atlasPulls) { p.ownArticlesFailed = true },
		Verdict:    elsewhere,
		WantDrops:  map[string]string{"Q126|Q51": DropAnimated},
		WantClaims: 3,
	}, { // Test 16: A live-action/animated title's setting drops as set-only,
		// not as animated, when its article names only a place elsewhere.
		World: func(t *testing.T, p *atlasPulls) {
			feed(t, p, "mixed", map[string]string{"film": "Q126"})
		},
		Verdict:    elsewhere,
		WantDrops:  map[string]string{"Q53|Q34": DropSet, "Q53|Q1558": DropSet, "Q126|Q51": DropSet},
		WantClaims: 3,
	}, { // Test 17: A live-action/animated title keeps a place when its
		// article names no filming place.
		World: func(t *testing.T, p *atlasPulls) {
			feed(t, p, "mixed", map[string]string{"film": "Q126"})
		},
		Verdict:    func(SetClaim) SetVerdict { return SetVerdict{Known: true} },
		WantDrops:  map[string]string{},
		WantClaims: 3,
	}, { // Test 18: An animated title drops a place its article names no
		// filming place for.
		Verdict:    func(SetClaim) SetVerdict { return SetVerdict{Known: true} },
		WantDrops:  map[string]string{"Q126|Q51": DropAnimated},
		WantClaims: 3,
	}, { // Test 19: A stated contrast leaves Albuquerque unconfirmed, never
		// dropped, beside New Mexico, with only a place elsewhere named.
		Verdict: func(c SetClaim) SetVerdict {
			v := elsewhere(c)
			v.Contrast = c.Label == "Albuquerque"
			return v
		},
		WantDrops:  map[string]string{"Q53|Q34": DropSet, "Q53|Q1558": DropSet, "Q126|Q51": DropAnimated},
		WantClaims: 3,
	}, { // Test 20: A stated contrast leaves Albuquerque unconfirmed though
		// the article names no filming place, and New Mexico, with nothing
		// said, stays.
		Verdict: func(c SetClaim) SetVerdict {
			return SetVerdict{Known: true, Contrast: c.Label == "Albuquerque"}
		},
		WantDrops:  map[string]string{"Q53|Q34": DropSet, "Q126|Q51": DropAnimated},
		WantClaims: 3,
	}, { // Test 21: Set in Albuquerque and filmed instead at a place elsewhere.
		Verdict: func(c SetClaim) SetVerdict {
			return SetVerdict{Known: true, Mentioned: []string{"Salt Lake City"}, Instead: []string{"Salt Lake City"}}
		},
		WantDrops:  map[string]string{"Q53|Q34": DropSet, "Q53|Q1558": DropSet, "Q126|Q51": DropAnimated},
		WantClaims: 3,
	}, { // Test 22: Filmed instead in something that is no place states nothing.
		Verdict: func(c SetClaim) SetVerdict {
			return SetVerdict{Known: true, Mentioned: []string{"CinemaScope"}, Instead: []string{"CinemaScope"}}
		},
		WantDrops:  map[string]string{"Q126|Q51": DropAnimated},
		WantClaims: 3,
	}, { // Test 23: Filmed instead at a place inside Albuquerque keeps both.
		Verdict: func(c SetClaim) SetVerdict {
			return SetVerdict{Known: true, Instead: []string{"Old Town Albuquerque"}}
		},
		WantDrops:  map[string]string{"Q126|Q51": DropAnimated},
		WantClaims: 3,
	}, { // Test 24: A name inside the place outweighs a stated contrast.
		Verdict: func(c SetClaim) SetVerdict {
			return SetVerdict{Known: true, Contrast: true, Mentioned: []string{"Old Town Albuquerque"}}
		},
		WantDrops:  map[string]string{"Q126|Q51": DropAnimated},
		WantClaims: 3,
	}, { // Test 25: A place named around Albuquerque outweighs a stated contrast.
		Verdict: func(c SetClaim) SetVerdict {
			return SetVerdict{Known: true, Contrast: true, Named: []string{"New Mexico"}}
		},
		WantDrops:  map[string]string{"Q126|Q51": DropAnimated},
		WantClaims: 3,
	}, { // Test 26: The own-language article keeps a place the English one
		// states a contrast against.
		World: frenchArticle,
		Verdict: func(c SetClaim) SetVerdict {
			if c.Wiki == "fr" {
				return SetVerdict{Known: true, Backed: true}
			}
			v := elsewhere(c)
			v.Contrast = true
			return v
		},
		WantDrops:  map[string]string{"Q126|Q51": DropAnimated},
		WantClaims: 5,
	}, { // Test 27: With the own-language pull failed, a stated contrast leaves
		// the place unconfirmed.
		World: func(_ *testing.T, p *atlasPulls) { p.ownArticlesFailed = true },
		Verdict: func(c SetClaim) SetVerdict {
			v := elsewhere(c)
			v.Contrast = c.Label == "Albuquerque"
			return v
		},
		WantDrops:  map[string]string{"Q53|Q34": DropSet, "Q126|Q51": DropAnimated},
		WantClaims: 3,
	}, { // Test 28: A documentary keeps a place its article states a contrast against.
		World: func(t *testing.T, p *atlasPulls) {
			feed(t, p, "nonfiction", map[string]string{"film": "Q53"})
		},
		Verdict:    func(SetClaim) SetVerdict { return SetVerdict{Known: true, Contrast: true} },
		WantDrops:  map[string]string{"Q126|Q51": DropAnimated},
		WantClaims: 1,
	}, { // Test 29: An animated title's place drops as animated, not on a contrast.
		Verdict:    func(SetClaim) SetVerdict { return SetVerdict{Known: true, Contrast: true} },
		WantDrops:  map[string]string{"Q53|Q34": DropSet, "Q53|Q1558": DropSet, "Q126|Q51": DropAnimated},
		WantClaims: 3,
	}, { // Test 30: An article that backs the place outweighs a stated contrast.
		Verdict:    func(SetClaim) SetVerdict { return SetVerdict{Known: true, Backed: true, Contrast: true} },
		WantDrops:  map[string]string{},
		WantClaims: 3,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			a := namedServer(t, map[string][]string{
				"Old Town Albuquerque": {"Q900", "Q34", "Q1558", "Q30"},
				"United States":        {"Q30"},
				"New Mexico":           {"Q1558", "Q30"},
				"Salt Lake City":       {"Q23", "Q30"},
			})
			asked := 0
			a.backer = BackerFunc(func(_ context.Context, claims []SetClaim) ([]SetVerdict, error) {
				asked += len(claims)
				out := make([]SetVerdict, len(claims))
				for i, c := range claims {
					out[i] = test.Verdict(c)
				}
				return out, nil
			})
			world := dropWorld(t)
			if test.World != nil {
				test.World(t, world)
			}
			got := a.decideDrops(t.Context(), world)
			if diff := cmp.Diff(test.WantDrops, got); diff != "" {
				t.Errorf("drops mismatch (-want +got):\n%s", diff)
			}
			if asked != test.WantClaims {
				t.Errorf("asked about %d claims, want %d", asked, test.WantClaims)
			}
		})
	}
}

// TestDecideDropsNamedFailure checks that when the named-place lookup fails,
// a pair whose article names any place stays rather than drop on a guess,
// while an animated place still drops.
func TestDecideDropsNamedFailure(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)
	a := NewAtlas(New(WithEndpoint(srv.URL)), WithAtlasPullClient(srv.Client()))
	a.backer = BackerFunc(func(_ context.Context, claims []SetClaim) ([]SetVerdict, error) {
		out := make([]SetVerdict, len(claims))
		for i, c := range claims {
			if c.Label == "Albuquerque" {
				out[i] = SetVerdict{Known: true, Named: []string{"Old Town Albuquerque"}}
				continue
			}
			out[i] = SetVerdict{Known: true}
		}
		return out, nil
	})
	got := a.decideDrops(t.Context(), dropWorld(t))
	want := map[string]string{"Q126|Q51": DropAnimated}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("drops mismatch (-want +got):\n%s", diff)
	}
}

// TestNamedFor checks which names are hubs named for a place.
func TestNamedFor(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Name  string
		Label string
		Want  bool
	}{{ // Test 0: An airport named for its city, though it stands outside it.
		Name: "Marseille Provence Airport", Label: "Marseille", Want: true,
	}, { // Test 1: A station, folded.
		Name: "Malaga Maria Zambrano station", Label: "Málaga", Want: true,
	}, { // Test 2: A place that only starts with the name is no hub.
		Name: "Georgia (U.S. state)", Label: "Georgia", Want: false,
	}, { // Test 3: A hub named for another place.
		Name: "Heathrow Airport", Label: "London", Want: false,
	}, { // Test 4: The place itself is no hub.
		Name: "Marseille", Label: "Marseille", Want: false,
	}, { // Test 5: An empty label matches nothing.
		Name: "Airport", Label: "", Want: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := namedFor(test.Name, test.Label); got != test.Want {
				t.Errorf("namedFor(%q, %q) = %v, want %v", test.Name, test.Label, got, test.Want)
			}
		})
	}
}

// TestNormalTitle checks titles are written the way Wikipedia stores them.
func TestNormalTitle(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In   string
		Want string
	}{{ // Test 0: Underscores, extra spaces, and a lowercase start.
		In: " grand_Central  Terminal", Want: "Grand Central Terminal",
	}, { // Test 1: A title that starts with a letter outside ASCII.
		In: "élysée Palace", Want: "Élysée Palace",
	}, { // Test 2: Nothing.
		In: " ", Want: "",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := normalTitle(test.In); got != test.Want {
				t.Errorf("got %q, want %q", got, test.Want)
			}
		})
	}
}

// TestAssembleDrops checks that dropped and wrong places leave the place
// index, that a set-only place stays unconfirmed, that a wrong pair beats a
// set-only one, that a title with none left is gone, and that the drops and
// unconfirmed places answer by title and by place.
func TestAssembleDrops(t *testing.T) {
	t.Parallel()
	p := dropWorld(t)
	drops := map[string]string{
		"Q53|Q34": DropSet, "Q53|Q1558": DropSet, "Q126|Q51": DropAnimated, "Q77|Q220": DropSet,
	}
	wrong := map[string][]string{"tt0113277": {"Q30"}, "tt0475293": {"Q34"}}
	data := assembleAtlas(time.Unix(0, 0), p, drops, wrong, nil)
	data.index()

	var titles []string
	for _, f := range data.Films {
		titles = append(titles, f.Title)
	}
	if diff := cmp.Diff([]string{"High School Musical", "Set Only"}, titles); diff != "" {
		t.Errorf("titles mismatch (-want +got):\n%s", diff)
	}
	hsm := func(unconfirmed bool) []Film {
		film := Film{Title: "High School Musical", IMDBID: "tt0475293"}
		if unconfirmed {
			film.Unconfirmed, film.Why, film.Item = true, DropSet, "Q1558"
		}
		return []Film{film}
	}
	places := []struct {
		Item string
		Want []Film
	}{
		{Item: "Q30", Want: hsm(false)},
		{Item: "Q1558", Want: hsm(true)},
		{Item: "Q34"},
		{Item: "Q220", Want: []Film{{Title: "Set Only", IMDBID: "tt7777777", Unconfirmed: true, Why: DropSet, Item: "Q220"}}},
	}
	for _, place := range places {
		got := data.filmsAt([]string{place.Item})
		for i := range got {
			got[i].Place = ""
		}
		if diff := cmp.Diff(place.Want, got, cmpopts.EquateEmpty()); diff != "" {
			t.Errorf("%s mismatch (-want +got):\n%s", place.Item, diff)
		}
	}
	if data.Rules != atlasRules {
		t.Errorf("rules = %d, want %d", data.Rules, atlasRules)
	}

	a := NewAtlas(New())
	a.swap(data)
	for imdbID, want := range map[string][]Dropped{
		"tt0475293": {{Label: "Albuquerque", Why: DropWrong}},
		"tt0113277": {{Label: "Los Angeles", Why: DropWrong}},
		"tt0366548": {{Label: "Antarctica", Why: DropAnimated}},
		"tt7777777": nil,
	} {
		if diff := cmp.Diff(want, a.DroppedFor(imdbID), cmpopts.EquateEmpty()); diff != "" {
			t.Errorf("dropped for %s mismatch (-want +got):\n%s", imdbID, diff)
		}
	}
	for imdbID, want := range map[string][]string{
		"tt0475293": {"New Mexico"}, "tt7777777": {"Rome"}, "tt0113277": nil,
	} {
		if diff := cmp.Diff(want, a.UnconfirmedFor(imdbID), cmpopts.EquateEmpty()); diff != "" {
			t.Errorf("unconfirmed for %s mismatch (-want +got):\n%s", imdbID, diff)
		}
	}
	counts := map[string]int{}
	for _, i := range data.droppedAt["Q30"] {
		counts[data.Dropped[i].Why]++
	}
	if diff := cmp.Diff(map[string]int{DropWrong: 2}, counts, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("United States drops mismatch (-want +got):\n%s", diff)
	}
}

// TestAssembleConfirmedRow checks a spot one row keeps unconfirmed and
// another row of the same title keeps confirmed is confirmed, as when two
// episodes of a series were shot at one place.
func TestAssembleConfirmedRow(t *testing.T) {
	t.Parallel()
	p := newAtlasPulls()
	feed(t, p, "films",
		map[string]string{"film": "Q1", "imdb": "tt0000001", "links": "5", "spot": "Q34"},
		map[string]string{"film": "Q2", "imdb": "tt0000001", "links": "5", "spot": "Q34"},
	)
	feed(t, p, "film labels",
		map[string]string{"film": "Q1", "filmLabel": "Pilot"}, map[string]string{"film": "Q2", "filmLabel": "Pilot"})
	feed(t, p, "spot labels", map[string]string{"spot": "Q34", "spotLabel": "Albuquerque"})
	data := assembleAtlas(time.Unix(0, 0), p, map[string]string{"Q1|Q34": DropSet}, nil, nil)
	data.index()
	if len(data.Unconfirmed) != 0 {
		t.Errorf("unconfirmed = %v, want none", data.Unconfirmed)
	}
	if got := data.filmsAt([]string{"Q34"}); len(got) != 1 || got[0].Unconfirmed {
		t.Errorf("Albuquerque lists %+v, want one confirmed title", got)
	}
}

// TestAssembleConfirmed checks a confirmed pair keeps the spots at or within
// its place whatever the drop check says, and that a wrong pair beats it.
func TestAssembleConfirmed(t *testing.T) {
	t.Parallel()
	drops := map[string]string{
		"Q53|Q34": DropSet, "Q53|Q1558": DropSet, "Q126|Q51": DropAnimated, "Q77|Q220": DropSet,
	}
	tests := []struct {
		Wrong     map[string][]string
		Confirmed map[string][]string
		Item      string
		Want      []Film
	}{{ // Test 0: A set-only spot the pair names is kept confirmed.
		Confirmed: map[string][]string{"tt7777777": {"Q220"}}, Item: "Q220",
		Want: []Film{{Title: "Set Only", IMDBID: "tt7777777"}},
	}, { // Test 1: An animated drop the pair names is kept.
		Confirmed: map[string][]string{"tt0366548": {"Q51"}}, Item: "Q51",
		Want: []Film{{Title: "Happy Feet", IMDBID: "tt0366548"}},
	}, { // Test 2: A spot inside the pair's place is kept confirmed.
		Confirmed: map[string][]string{"tt0475293": {"Q1558"}}, Item: "Q34",
		Want: []Film{{Title: "High School Musical", IMDBID: "tt0475293"}},
	}, { // Test 3: A wrong pair beats a confirmed one.
		Wrong:     map[string][]string{"tt0475293": {"Q34"}},
		Confirmed: map[string][]string{"tt0475293": {"Q34"}}, Item: "Q34",
	}, { // Test 4: A pair for another title changes nothing.
		Confirmed: map[string][]string{"tt0113277": {"Q220"}}, Item: "Q220",
		Want: []Film{{Title: "Set Only", IMDBID: "tt7777777", Unconfirmed: true, Why: DropSet, Item: "Q220"}},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			data := assembleAtlas(time.Unix(0, 0), dropWorld(t), drops, test.Wrong, test.Confirmed)
			data.index()
			got := data.filmsAt([]string{test.Item})
			for i := range got {
				got[i].Place = ""
			}
			if diff := cmp.Diff(test.Want, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("%s mismatch (-want +got):\n%s", test.Item, diff)
			}
		})
	}
}
