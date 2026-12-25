package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/model"
)

// TestTellApart checks only films that share a name and year in one list get
// their director, and that an unknown film or a series gets nothing.
func TestTellApart(t *testing.T) {
	t.Parallel()
	list := []model.Movie{
		{Title: "Heat", Year: 1995, TMDBID: 1},
		{Title: "HEAT", Year: 1995},
		{Title: "Heat", Year: 1995, TMDBID: 77, Media: model.MediaTV},
		{Title: "Heat", Year: 1986, TMDBID: 1},
		{Title: "Undated", TMDBID: 1},
		{Title: "Undated", TMDBID: 1},
	}
	newTestServer(t).tellApart(t.Context(), list)
	got := make([]string, len(list))
	for i, m := range list {
		got[i] = m.DirectedBy
	}
	if diff := cmp.Diff([]string{"Michael Mann", "", "", "", "", ""}, got); diff != "" {
		t.Errorf("directors mismatch (-want +got):\n%s", diff)
	}
}

// TestTwinCards checks a card shows the director beside the year of a twin,
// and only the year of any other title.
func TestTwinCards(t *testing.T) {
	t.Parallel()
	rec := httptest.NewRecorder()
	newTestServer(t).render(rec, http.StatusOK, "index.html", pageData{
		Place: &placeView{Key: "Q1", Name: "Chennai", Path: "/place/chennai"}, PlaceTotal: 2,
		PlaceMovies: []model.Movie{
			{Title: "David", Year: 2013, TMDBID: 5, DirectedBy: "Bejoy Nambiar"},
			{Title: "Heat", Year: 1995, TMDBID: 1},
		},
	})
	for _, want := range []string{
		`<span class="year-badge">2013 · Bejoy Nambiar</span>`,
		`title="David (2013, directed by Bejoy Nambiar)"`,
		`<span class="year-badge">1995</span>`, `title="Heat (1995)"`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("page lacks %q", want)
		}
	}
}
