package web

import (
	"bytes"
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/locate"
	"github.com/dcadolph/cinatlas/internal/model"
)

// TestMarkedTitle checks a place only a category records is listed last and
// counted, and is never in the verdict, the description, the link picture, or
// the page's facts.
func TestMarkedTitle(t *testing.T) {
	t.Parallel()
	marked := model.ResolvedLocation("Dhaka", "wikipedia category", 23.8, 90.4)
	marked.CategoryOnly = true
	both := &model.Movie{Title: "Jaat", Year: 2025,
		Locations: []model.Location{marked, model.ResolvedLocation("Mumbai", "wikidata", 19, 72.8)}}
	alone := &model.Movie{Title: "Jaat", Year: 2025, Locations: []model.Location{marked}}
	if got := leadFirst(both); got[0].Name != "Mumbai" {
		t.Errorf("first place = %s, want Mumbai", got[0].Name)
	}
	if diff := cmp.Diff(verdict{Shot: "Mumbai", Weak: true}, titleVerdict(both)); diff != "" {
		t.Errorf("verdict mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(verdict{}, titleVerdict(alone)); diff != "" {
		t.Errorf("lone verdict mismatch (-want +got):\n%s", diff)
	}
	want := "Where Jaat (2025) was filmed, by Wikipedia's categories alone."
	if got := titleDescription(alone); got != want {
		t.Errorf("description = %q, want %q", got, want)
	}
	if got := titleCard(both).Shot; len(got) != 1 {
		t.Errorf("the picture pins %d places, want 1", len(got))
	}
	if got := titleCard(alone); len(got.Shot) != 0 || len(got.Detail) != 0 {
		t.Errorf("the picture says %+v of a place only a category records", got)
	}
	if got := placeNames(both.Locations); len(got) != 1 {
		t.Errorf("facts name %v, want only Mumbai", got)
	}
	if got := titleCoverage(both).Line; !strings.Contains(got, "Only a Wikipedia category records 1 of them.") {
		t.Errorf("coverage = %q, want the marked place counted", got)
	}
}

// townAtlas is fakeAtlas with one place of numbered titles, the contradicted
// ones last.
type townAtlas struct {
	fakeAtlas
	// counted is how many titles count toward the place.
	counted int
	// contradicted is how many more have articles that name other places.
	contradicted int
}

// At returns one page of the town's titles.
func (a townAtlas) At(_ context.Context, _ string, query locate.AtQuery) (*locate.AtResult, error) {
	result := &locate.AtResult{Total: a.counted + a.contradicted, Counted: a.counted}
	for i := query.Offset; i < min(result.Total, query.Offset+query.Limit); i++ {
		result.Movies = append(result.Movies, model.Movie{TMDBID: i + 1, Title: fmt.Sprintf("Film %d", i)})
	}
	return result, nil
}

// TestContradictedHeading checks the heading over a place's contradicted
// titles stands once on each page that shows any, right above the first, and
// that the films answer marks the same titles.
func TestContradictedHeading(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Town       townAtlas
		Page       int
		WantBefore int
		WantAfter  int
	}{{ // Test 0: Both kinds on one page.
		Town: townAtlas{counted: 9, contradicted: 3}, Page: 1, WantBefore: 9, WantAfter: 3,
	}, { // Test 1: The contradicted ones start on a later page.
		Town: townAtlas{counted: 26, contradicted: 3}, Page: 1, WantBefore: 24,
	}, { // Test 2: That later page.
		Town: townAtlas{counted: 26, contradicted: 3}, Page: 2, WantBefore: 2, WantAfter: 3,
	}, { // Test 3: They start a page.
		Town: townAtlas{counted: 24, contradicted: 3}, Page: 2, WantAfter: 3,
	}, { // Test 4: They started on an earlier page.
		Town: townAtlas{counted: 9, contradicted: 20}, Page: 2, WantAfter: 5,
	}, { // Test 5: There are none.
		Town: townAtlas{counted: 9}, Page: 1, WantBefore: 9,
	}, { // Test 6: There are no others.
		Town: townAtlas{contradicted: 1}, Page: 1, WantAfter: 1,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			s := newTestServer(t)
			s.locator = test.Town
			site := httptest.NewServer(s.Routes())
			t.Cleanup(site.Close)
			_, body := fetch(t, site, fmt.Sprintf("/place?q=Town&page=%d", test.Page))
			before, after, _ := strings.Cut(body, `<h2 class="shelf-note">`)
			got := []int{strings.Count(before, `class="shelf-card"`), strings.Count(after, `class="shelf-card"`)}
			want := []int{test.WantBefore, test.WantAfter}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("titles before and after mismatch (-want +got):\n%s", diff)
			}
			_, body = fetch(t, site, fmt.Sprintf("/place/films?q=Town&offset=%d", (test.Page-1)*maxPlaceMovies))
			marked := strings.Count(body, `"contradicted":true`)
			got = []int{strings.Count(body, `"title":`) - marked, marked}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("films answer mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestContradictedNote checks the heading's words for none, one, and more.
func TestContradictedNote(t *testing.T) {
	t.Parallel()
	want := []string{"",
		"Not confirmed: Wikipedia lists this one here, but its article names other places.",
		"Not confirmed: Wikipedia lists these here, but their articles name other places."}
	for titles, note := range want {
		if got := contradictedNote(titles); got != note {
			t.Errorf("note for %d = %q, want %q", titles, got, note)
		}
	}
}

// TestMarkedCard checks a marked title's card on a place page and in the
// films answer links its category, and a plain one does not.
func TestMarkedCard(t *testing.T) {
	t.Parallel()
	const link = "https://en.wikipedia.org/wiki/Category:Films_shot_in_Dhaka"
	s := newTestServer(t)
	marked := model.Movie{TMDBID: 1, Title: "Marked", CategoryURL: link}
	plain := model.Movie{TMDBID: 2, Title: "Plain"}
	var page bytes.Buffer
	data := pageData{Place: &placeView{Name: "Dhaka", Path: "/place/dhaka"}, PlaceMovies: []model.Movie{plain, marked}}
	if err := s.tmpl.ExecuteTemplate(&page, "index.html", data); err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(page.String(), "Wikipedia category only"); got != 1 {
		t.Errorf("the page marks %d titles, want 1", got)
	}
	if !strings.Contains(page.String(), link) {
		t.Error("the mark does not link the category")
	}
	if toPlaceFilm(marked).Category != link || toPlaceFilm(plain).Category != "" {
		t.Error("the films answer does not carry the mark")
	}
}
