package render

import (
	"bytes"
	"strings"
	"testing"

	"github.com/dcadolph/cinatlas/internal/model"
)

// TestCast checks the cast view formatting.
func TestCast(t *testing.T) {
	t.Parallel()
	m := model.Movie{
		Title:    "Heat",
		Year:     1995,
		Director: "Michael Mann",
		Cast:     []model.Person{{Name: "Al Pacino", Character: "Vincent Hanna"}},
		IMDBURL:  "https://www.imdb.com/title/tt0113277/",
	}
	want := "Heat (1995)\n" +
		"Directed by Michael Mann\n" +
		"Cast:\n" +
		"  Al Pacino as Vincent Hanna\n" +
		"IMDB: https://www.imdb.com/title/tt0113277/\n"
	var b bytes.Buffer
	if err := Cast(&b, m); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := b.String(); got != want {
		t.Errorf("Cast\n got %q\nwant %q", got, want)
	}
}

// TestWhere checks the filming-location view formatting.
func TestWhere(t *testing.T) {
	t.Parallel()
	m := model.Movie{
		Title:     "Fargo",
		Year:      1996,
		Locations: []model.Location{{Name: "Bismarck", MapsURL: "https://maps/x"}},
		SetIn:     []model.Location{{Name: "Fargo"}},
		StandIns: []model.StandIn{{
			Shot: model.Location{Name: "Bismarck"}, Played: model.Location{Name: "Fargo"}, KM: 1305.4,
		}},
		IMDBURL: "https://www.imdb.com/title/tt0116282/",
	}
	want := "Fargo (1996)\n" +
		"Filmed in:\n" +
		"  Bismarck  https://maps/x\n" +
		"Set in:\n" +
		"  Fargo\n" +
		"Set in one place, filmed in another:\n" +
		"  Set in Fargo, filmed in Bismarck, 1,305 km away\n" +
		"IMDB: https://www.imdb.com/title/tt0116282/\n"
	var b bytes.Buffer
	if err := Where(&b, m); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := b.String(); got != want {
		t.Errorf("Where\n got %q\nwant %q", got, want)
	}
}

// TestWhereNearbySettings checks a stand-in for a title with several
// settings in one region names them and says what its distance measures to.
func TestWhereNearbySettings(t *testing.T) {
	t.Parallel()
	m := model.Movie{
		Title:     "Marie Antoinette",
		Year:      2006,
		Locations: []model.Location{{Name: "Prague", MapsURL: "https://maps/p"}},
		StandIns: []model.StandIn{{
			Shot: model.Location{Name: "Prague"}, Played: model.Location{Name: "Paris"}, KM: 885,
			Nearby: []string{"Versailles"},
		}},
	}
	want := "Marie Antoinette (2006)\n" +
		"Filmed in:\n" +
		"  Prague  https://maps/p\n" +
		"Set in one place, filmed in another:\n" +
		"  Set in Paris and Versailles, filmed in Prague, 885 km from Paris\n"
	var b bytes.Buffer
	if err := Where(&b, m); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := b.String(); got != want {
		t.Errorf("Where\n got %q\nwant %q", got, want)
	}
}

// TestWatch checks the availability view: included and pay-extra groups, the
// owned mark, region, and the JustWatch link.
func TestWatch(t *testing.T) {
	t.Parallel()
	m := model.Movie{
		Title:       "Heat",
		Year:        1995,
		WatchRegion: "US",
		Availability: []model.Availability{
			{Provider: "Max", Kinds: []string{model.AccessStream}, Owned: true},
			{Provider: "Apple TV", Kinds: []string{model.AccessRent, model.AccessBuy}},
		},
		WatchURL: "https://watch/x",
		IMDBURL:  "https://www.imdb.com/title/tt0113277/",
	}
	want := "Heat (1995)\n" +
		"Streaming in US:\n" +
		"Included:\n" +
		"  Max (stream) ✓ you have this\n" +
		"Rent or buy:\n" +
		"  Apple TV (rent · buy)\n" +
		"All watch options: https://watch/x\n" +
		"IMDB: https://www.imdb.com/title/tt0113277/\n"
	var b bytes.Buffer
	if err := Watch(&b, m); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := b.String(); got != want {
		t.Errorf("Watch\n got %q\nwant %q", got, want)
	}
}

// TestWatchNone checks the not-streaming path with a watch-options fallback.
func TestWatchNone(t *testing.T) {
	t.Parallel()
	m := model.Movie{
		Title:       "Obscure Film",
		WatchRegion: "US",
		WatchURL:    "https://watch/y",
	}
	want := "Obscure Film\n" +
		"Not streaming in US right now.\n" +
		"Check watch options: https://watch/y\n"
	var b bytes.Buffer
	if err := Watch(&b, m); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := b.String(); got != want {
		t.Errorf("WatchNone\n got %q\nwant %q", got, want)
	}
}

// TestWatchUnknown checks a failed availability fetch never reads as "not
// streaming".
func TestWatchUnknown(t *testing.T) {
	t.Parallel()
	m := model.Movie{Title: "Heat", WatchRegion: "US", WatchUnknown: true}
	want := "Heat\n" +
		"Streaming info for US is unavailable right now. Try again in a minute.\n"
	var b bytes.Buffer
	if err := Watch(&b, m); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := b.String(); got != want {
		t.Errorf("WatchUnknown\n got %q\nwant %q", got, want)
	}
}

// TestPerson checks the person view formatting.
func TestPerson(t *testing.T) {
	t.Parallel()
	p := model.Person{
		Name:     "Michael Mann",
		KnownFor: "Directing",
		Credits:  []model.Credit{{Title: "Collateral", Year: 2004, Job: "Director"}},
		IMDBURL:  "https://www.imdb.com/name/nm0000520/",
	}
	want := "Michael Mann (Directing)\n" +
		"  2004  Collateral (Director)\n" +
		"IMDB: https://www.imdb.com/name/nm0000520/\n"
	var b bytes.Buffer
	if err := Person(&b, p); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := b.String(); got != want {
		t.Errorf("Person\n got %q\nwant %q", got, want)
	}
}

// TestCastSeries checks a series prints its run of years and its creators.
func TestCastSeries(t *testing.T) {
	t.Parallel()
	m := model.Movie{
		Title: "Breaking Bad", Year: 2008, Media: model.MediaTV,
		Series: &model.Series{Status: "Ended", EndYear: 2013, Creators: []string{"Vince Gilligan"}},
		Cast:   []model.Person{{Name: "Bryan Cranston", Character: "Walter White"}},
	}
	var b bytes.Buffer
	if err := Cast(&b, m); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, want := range []string{"Breaking Bad (2008–2013)\n", "Created by Vince Gilligan\n", "Bryan Cranston"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("output missing %q:\n%s", want, b.String())
		}
	}
}
