package wikidata

import (
	"context"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// rows builds a pull's answer, each row mapping a variable to its value.
// Values that start with Q are written as entity URIs.
func rows(in ...map[string]string) sparqlResponse {
	var r sparqlResponse
	for _, row := range in {
		out := map[string]sparqlValue{}
		for k, v := range row {
			if len(v) > 1 && v[0] == 'Q' {
				v = entityPrefix + v
			}
			out[k] = sparqlValue{Value: v}
		}
		r.Results.Bindings = append(r.Results.Bindings, out)
	}
	return r
}

// dropWorld is a small world for the drop rules. High School Musical (Q53)
// is set in Albuquerque (Q34) within New Mexico (Q1558) within the United
// States (Q30), and is recorded as filmed in Albuquerque, New Mexico, and
// Salt Lake City (Q23). Happy Feet (Q126) is animated and recorded as filmed
// in Antarctica (Q51). Set Only (Q77) has no article and is set and filmed in
// Rome (Q220). Heat (Q99) is filmed in Los Angeles (Q65) and set nowhere.
func dropWorld() *atlasPulls {
	film := func(item, imdb, links, spot string) map[string]string {
		return map[string]string{"film": item, "imdb": imdb, "links": links, "spot": spot}
	}
	return &atlasPulls{
		films: rows(
			film("Q53", "tt0475293", "40", "Q34"), film("Q53", "tt0475293", "40", "Q1558"),
			film("Q53", "tt0475293", "40", "Q23"), film("Q126", "tt0366548", "60", "Q51"),
			film("Q77", "tt7777777", "5", "Q220"), film("Q99", "tt0113277", "80", "Q65"),
		),
		filmLabels: rows(
			map[string]string{"film": "Q53", "filmLabel": "High School Musical"},
			map[string]string{"film": "Q126", "filmLabel": "Happy Feet"},
			map[string]string{"film": "Q77", "filmLabel": "Set Only"},
			map[string]string{"film": "Q99", "filmLabel": "Heat"},
		),
		spotLabels: rows(
			map[string]string{"spot": "Q34", "spotLabel": "Albuquerque"},
			map[string]string{"spot": "Q1558", "spotLabel": "New Mexico"},
			map[string]string{"spot": "Q23", "spotLabel": "Salt Lake City"},
			map[string]string{"spot": "Q51", "spotLabel": "Antarctica"},
			map[string]string{"spot": "Q220", "spotLabel": "Rome"},
			map[string]string{"spot": "Q65", "spotLabel": "Los Angeles"},
		),
		ancestry: rows(
			map[string]string{"spot": "Q34", "anc": "Q1558"}, map[string]string{"spot": "Q34", "anc": "Q30"},
			map[string]string{"spot": "Q1558", "anc": "Q30"}, map[string]string{"spot": "Q23", "anc": "Q30"},
			map[string]string{"spot": "Q65", "anc": "Q30"},
		),
		settings: rows(
			map[string]string{"film": "Q53", "set": "Q34"}, map[string]string{"film": "Q126", "set": "Q51"},
			map[string]string{"film": "Q77", "set": "Q220"},
		),
		settingAncestry: rows(
			map[string]string{"set": "Q34", "anc": "Q34"}, map[string]string{"set": "Q34", "anc": "Q1558"},
			map[string]string{"set": "Q34", "anc": "Q30"}, map[string]string{"set": "Q51", "anc": "Q51"},
			map[string]string{"set": "Q220", "anc": "Q220"},
		),
		articles: rows(
			map[string]string{"film": "Q53", "article": "https://en.wikipedia.org/wiki/High_School_Musical"},
			map[string]string{"film": "Q126", "article": "https://en.wikipedia.org/wiki/Happy_Feet"},
			map[string]string{"film": "Q99", "article": "https://en.wikipedia.org/wiki/Heat_(1995_film)"},
		),
		spotArticles: rows(
			map[string]string{"spot": "Q34", "article": "https://en.wikipedia.org/wiki/Albuquerque,_New_Mexico"},
		),
		animated: rows(map[string]string{"film": "Q126"}),
	}
}

// TestDecideDrops checks which places each rule leaves out, and what the
// article check was asked.
func TestDecideDrops(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Backer     func(claims []SetClaim) ([]SetVerdict, error)
		WantDrops  map[string]string
		WantClaims []SetClaim
	}{{ // Test 0: The article backs neither doubtful place, so both drop.
		Backer: func(claims []SetClaim) ([]SetVerdict, error) {
			out := make([]SetVerdict, len(claims))
			for i := range out {
				out[i] = SetVerdict{Known: true}
			}
			return out, nil
		},
		WantDrops: map[string]string{
			"Q53|Q34": DropSet, "Q53|Q1558": DropSet, "Q126|Q51": DropAnimated, "Q77|Q220": DropSet,
		},
	}, { // Test 1: The article backs New Mexico, so only Albuquerque drops.
		Backer: func(claims []SetClaim) ([]SetVerdict, error) {
			out := make([]SetVerdict, len(claims))
			for i, c := range claims {
				out[i] = SetVerdict{Known: true, Backed: c.Label == "New Mexico"}
			}
			return out, nil
		},
		WantDrops: map[string]string{"Q53|Q34": DropSet, "Q126|Q51": DropAnimated, "Q77|Q220": DropSet},
	}, { // Test 2: An article that could not be read keeps its places.
		Backer: func(claims []SetClaim) ([]SetVerdict, error) {
			return make([]SetVerdict, len(claims)), fmt.Errorf("read failed")
		},
		WantDrops: map[string]string{"Q126|Q51": DropAnimated, "Q77|Q220": DropSet},
	}, { // Test 3: With no backer, doubtful places with an article stay.
		WantDrops: map[string]string{"Q126|Q51": DropAnimated, "Q77|Q220": DropSet},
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
			got := a.decideDrops(t.Context(), dropWorld())
			if diff := cmp.Diff(test.WantDrops, got); diff != "" {
				t.Errorf("drops mismatch (-want +got):\n%s", diff)
			}
			if test.Backer == nil {
				return
			}
			want := []SetClaim{
				{Article: "High School Musical", Place: "Albuquerque, New Mexico", Label: "Albuquerque"},
				{Article: "High School Musical", Label: "New Mexico"},
			}
			if diff := cmp.Diff(want, asked); diff != "" {
				t.Errorf("claims mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestAssembleDrops checks that dropped and wrong places leave the place
// index, that a title with none left is gone, and that the drops answer by
// title and by place.
func TestAssembleDrops(t *testing.T) {
	t.Parallel()
	p := dropWorld()
	drops := map[string]string{
		"Q53|Q34": DropSet, "Q53|Q1558": DropSet, "Q126|Q51": DropAnimated, "Q77|Q220": DropSet,
	}
	wrong := map[string][]string{"tt0113277": {"Q30"}}
	data := assembleAtlas(time.Unix(0, 0), p, drops, wrong)
	data.index()

	var titles []string
	for _, f := range data.Films {
		titles = append(titles, f.Title)
	}
	if diff := cmp.Diff([]string{"High School Musical"}, titles); diff != "" {
		t.Errorf("titles mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"High School Musical"}, filmTitles(data.filmsAt([]string{"Q30"}))); diff != "" {
		t.Errorf("United States mismatch (-want +got):\n%s", diff)
	}
	if got := data.filmsAt([]string{"Q34"}); len(got) != 0 {
		t.Errorf("Albuquerque lists %v, want nothing", filmTitles(got))
	}
	if data.Rules != atlasRules {
		t.Errorf("rules = %d, want %d", data.Rules, atlasRules)
	}

	a := NewAtlas(New())
	a.swap(data)
	gotFor := a.DroppedFor("tt0475293")
	sort.Slice(gotFor, func(i, j int) bool { return gotFor[i].Label < gotFor[j].Label })
	wantFor := []Dropped{{Label: "Albuquerque", Why: DropSet}, {Label: "New Mexico", Why: DropSet}}
	if diff := cmp.Diff(wantFor, gotFor); diff != "" {
		t.Errorf("dropped for mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]Dropped{{Label: "Los Angeles", Why: DropWrong}}, a.DroppedFor("tt0113277")); diff != "" {
		t.Errorf("wrong pair mismatch (-want +got):\n%s", diff)
	}
	if got := a.DroppedFor("tt0000000"); len(got) != 0 {
		t.Errorf("unknown title dropped %v, want nothing", got)
	}
	counts := map[string]int{}
	for _, i := range data.droppedAt["Q30"] {
		counts[data.Dropped[i].Why]++
	}
	if diff := cmp.Diff(map[string]int{DropSet: 2, DropWrong: 1}, counts, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("United States drops mismatch (-want +got):\n%s", diff)
	}
}

// filmTitles lists the titles of films in order.
func filmTitles(films []Film) []string {
	out := make([]string, 0, len(films))
	for _, f := range films {
		out = append(out, f.Title)
	}
	return out
}
