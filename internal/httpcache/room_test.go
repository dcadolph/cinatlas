package httpcache

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// TestRoom checks the volume is reported as measured, with the entries the
// last sweep left and none before the first one.
func TestRoom(t *testing.T) {
	t.Parallel()
	srv, _ := newBackend(t, http.StatusOK, "x")
	tr := New(t.TempDir(), time.Hour, WithMaxBytes(0), WithMinFree(0.1), WithSweepEvery(time.Hour))
	vol := volume{freeBytes: 500, totalBytes: 1000, freeFiles: 50, totalFiles: 100}
	tr.statVolume = func(string) (volume, error) { return vol, nil }
	room := func(want Room) {
		t.Helper()
		got, err := tr.Room()
		if err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("room mismatch (-want +got):\n%s", diff)
		}
	}
	room(Room{Slots: 100, FreeSlots: 50, Bytes: 1000, FreeBytes: 500, Answers: unswept})
	for _, path := range []string{"/a", "/b", "/c"} {
		get(t, tr, srv.URL+path)
	}
	tr.sweeping.Wait()
	tr.sweep(time.Now())
	room(Room{Slots: 100, FreeSlots: 50, Bytes: 1000, FreeBytes: 500, Answers: 3})
	vol.freeFiles = 8
	tr.sweep(time.Now())
	room(Room{Slots: 100, FreeSlots: 8, Bytes: 1000, FreeBytes: 500, Answers: 1})

	tr.statVolume = func(string) (volume, error) { return volume{}, errors.ErrUnsupported }
	if _, err := tr.Room(); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("err = %v, want %v", err, errors.ErrUnsupported)
	}
}

// TestRoomShort checks when a volume counts as short of file slots.
func TestRoomShort(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Room      Room
		WantShort bool
	}{{ // Test 0: Just under the share is short.
		Room: Room{Slots: 100, FreeSlots: 11}, WantShort: true,
	}, { // Test 1: The share itself is enough.
		Room: Room{Slots: 100, FreeSlots: 12},
	}, { // Test 2: A volume that counts no slots is never short.
		Room: Room{},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := test.Room.Short(0.12); got != test.WantShort {
				t.Errorf("Short = %v, want %v", got, test.WantShort)
			}
		})
	}
}
