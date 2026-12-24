package web

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/cinatlas/internal/httpcache"
)

// testRoom reports a fixed volume.
type testRoom httpcache.Room

// Room returns the fixed volume.
func (r *testRoom) Room() (httpcache.Room, error) { return httpcache.Room(*r), nil }

// TestFillerHoldsTitles checks that with few file slots free the filler still
// saves people and draws saved titles again, adds no new title, and adds them
// again once there is room.
func TestFillerHoldsTitles(t *testing.T) {
	t.Parallel()
	server, _ := newPlaceServer(t)
	if err := server.UsePageStore(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Second)
	server.pages.now = func() time.Time { return now }
	if err := server.pages.Put("/movie/1-heat", heatIMDB, []byte("heat"), false); err != nil {
		t.Fatal(err)
	}
	room := &testRoom{Slots: 100, FreeSlots: 11}
	server.UseRoom(room)
	now = now.Add(fillRenew + time.Minute)
	filler := newPageFiller(server, testCatalog{built: now, titles: []string{"tt404", heatIMDB}})
	filler.people = []listedPerson{{ID: 190, Name: "Clint Eastwood"}}
	next := func() string {
		job, _ := filler.next()
		return job.key
	}
	got := []string{next()}
	filler.failed.Put("person/190", struct{}{})
	got = append(got, next())
	room.FreeSlots = 12
	got = append(got, next())
	if diff := cmp.Diff([]string{"person/190", heatIMDB, "tt404"}, got); diff != "" {
		t.Errorf("order mismatch (-want +got):\n%s", diff)
	}
}

// TestLogRoom checks the line about the volume waits for the entries to be
// counted and splits the files by kind.
func TestLogRoom(t *testing.T) {
	t.Parallel()
	server, _ := newPlaceServer(t)
	var out bytes.Buffer
	server.log = slog.New(slog.NewTextHandler(&out, nil))
	if err := server.UsePageStore(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	for path, key := range map[string]string{
		"/movie/1-heat": heatIMDB, "/people/190-clint-eastwood": "person/190",
		"/place/austin-texas": "Q16559", "/place/iceland": "Q189",
	} {
		if err := server.pages.Put(path, key, []byte("x"), false); err != nil {
			t.Fatal(err)
		}
	}
	room := &testRoom{Slots: 100, FreeSlots: 30, Bytes: 1000, FreeBytes: 400, Answers: -1}
	server.UseRoom(room)
	if server.logRoom() || out.Len() > 0 {
		t.Errorf("logged %q before the entries were counted", out.String())
	}
	room.Answers = 60
	if !server.logRoom() {
		t.Error("nothing logged once the entries were counted")
	}
	want := "slots=100 slots_free=30 bytes=1000 bytes_free=400 answers=60 place_pages=2 person_pages=1 title_pages=1 other_files=6"
	if !strings.Contains(out.String(), want) {
		t.Errorf("log = %q, want %q", out.String(), want)
	}
}
