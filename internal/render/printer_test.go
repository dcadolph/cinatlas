package render

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/dcadolph/cinatlas/internal/fitfind"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

// errDisk is the failure testWriter returns once its budget is spent.
var errDisk = errors.New("disk full")

// testWriter accepts a fixed number of writes, then fails every later one.
type testWriter struct {
	// Budget is how many writes succeed before the writer starts failing.
	Budget int
	// Calls counts every write attempted, failed ones included.
	Calls int
	// Out holds what the successful writes wrote.
	Out strings.Builder
}

// Write records the call and fails once the budget is spent.
func (w *testWriter) Write(b []byte) (int, error) {
	w.Calls++
	if w.Calls > w.Budget {
		return 0, errDisk
	}
	return w.Out.Write(b)
}

// TestViewsReportWriteFailure checks every view returns the first write error,
// wrapped in ErrWrite, and stops writing once a write fails.
func TestViewsReportWriteFailure(t *testing.T) {
	t.Parallel()
	movie := model.Movie{
		Title: "Heat", Year: 1995, Directors: []model.Person{{Name: "Michael Mann"}},
		Cast:      []model.Person{{Name: "Al Pacino"}, {Name: "Robert De Niro"}},
		Locations: []model.Location{{Name: "Los Angeles"}},
		IMDBURL:   "https://www.imdb.com/title/tt0113277/",
	}
	stands := []wikidata.Stand{{
		Shot: "Vancouver", Played: "Seattle",
		Films: []wikidata.Film{{Title: "Twilight"}, {Title: "Agent Cody Banks"}},
	}}
	tests := []struct {
		View      func(io.Writer) error
		Name      string
		Budget    int
		WantCalls int
	}{{ // Test 0: Cast.
		Name: "Cast", Budget: 1, WantCalls: 2, View: func(w io.Writer) error { return Cast(w, movie) },
	}, { // Test 1: Watch with nothing streaming.
		Name: "Watch", Budget: 1, WantCalls: 2, View: func(w io.Writer) error { return Watch(w, movie) },
	}, { // Test 2: Where.
		Name: "Where", Budget: 1, WantCalls: 2, View: func(w io.Writer) error { return Where(w, movie) },
	}, { // Test 3: FilmsAt.
		Name: "FilmsAt", Budget: 1, WantCalls: 2, View: func(w io.Writer) error {
			return FilmsAt(w, "Los Angeles", []model.Movie{movie, movie})
		},
	}, { // Test 4: Person.
		Name: "Person", Budget: 1, WantCalls: 2, View: func(w io.Writer) error {
			return Person(w, model.Person{Name: "Al Pacino", Credits: []model.Credit{{Title: "Heat"}}})
		},
	}, { // Test 5: Fit.
		Name: "Fit", Budget: 1, WantCalls: 2, View: func(w io.Writer) error {
			return Fit(w, fitfind.Found{Fits: []fitfind.Result{{Movie: movie}, {Movie: movie}}})
		},
	}, { // Test 6: Fit with no results writes one line, so its first write fails.
		Name: "Fit empty", Budget: 0, WantCalls: 1, View: func(w io.Writer) error { return Fit(w, fitfind.Found{Excluded: 3}) },
	}, { // Test 7: Doubles.
		Name: "Doubles", Budget: 1, WantCalls: 2, View: func(w io.Writer) error { return Doubles(w, "Vancouver", stands, false) },
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			w := &testWriter{Budget: test.Budget}
			err := test.View(w)
			if !errors.Is(err, ErrWrite) || !errors.Is(err, errDisk) {
				t.Fatalf("%s: got error %v, want ErrWrite wrapping %v", test.Name, err, errDisk)
			}
			if w.Calls != test.WantCalls {
				t.Errorf("%s: %d writes attempted, want %d (stop after the first failure)",
					test.Name, w.Calls, test.WantCalls)
			}
		})
	}
}

// TestNewPrinterPanicsOnNilWriter checks a nil writer is caught as a developer error.
func TestNewPrinterPanicsOnNilWriter(t *testing.T) {
	t.Parallel()
	defer func() {
		if recover() == nil {
			t.Error("newPrinter(nil) did not panic")
		}
	}()
	newPrinter(nil)
}
