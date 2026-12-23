package web

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// testPageStore opens a store in dir that reads the time from now.
func testPageStore(t *testing.T, dir string, now *time.Time) *pageStore {
	t.Helper()
	store, err := openPageStore(dir)
	if err != nil {
		t.Fatalf("openPageStore: %v", err)
	}
	store.now = func() time.Time { return *now }
	return store
}

// storePaths lists the addresses a store serves.
func storePaths(store *pageStore) []string {
	paths := []string{}
	for _, page := range store.All() {
		paths = append(paths, page.Path)
	}
	return paths
}

// TestPageStoreKeepsPages checks pages come back whole after a restart, that
// a page that moved leaves its old address, and that old pages go.
func TestPageStoreKeepsPages(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "pages")
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	store := testPageStore(t, dir, &now)
	put := func(path, key, body string) {
		t.Helper()
		if err := store.Put(path, key, []byte(body), false); err != nil {
			t.Fatalf("Put(%s): %v", path, err)
		}
	}
	put("/movie/1-heat", "tt1", "heat")
	put("/place/austin", "Q1", "old austin")
	now = now.Add(time.Hour)
	put("/place/austin-texas", "Q1", "austin")

	// A restart reads the files alone.
	store = testPageStore(t, dir, &now)
	if diff := cmp.Diff([]string{"/movie/1-heat", "/place/austin-texas"}, storePaths(store)); diff != "" {
		t.Errorf("pages after a restart mismatch (-want +got):\n%s", diff)
	}
	if body, ok := store.Get("/place/austin-texas"); !ok || string(body) != "austin" {
		t.Errorf("Get = %q, %v, want the page", body, ok)
	}
	if _, ok := store.Get("/place/austin"); ok {
		t.Error("the page's old address still answers")
	}
	page, ok := store.Find("Q1")
	if !ok || page.Path != "/place/austin-texas" || !page.Built.Equal(now) {
		t.Errorf("Find(Q1) = %+v, %v, want the moved page built at %v", page, ok, now)
	}

	// The film is an hour older, so it goes first.
	now = now.Add(savedPageKeep)
	if _, ok := store.Get("/movie/1-heat"); ok {
		t.Error("a page past its keep is still served")
	}
	if got := store.Expire(); got != 1 {
		t.Errorf("Expire dropped %d pages, want 1", got)
	}
	store.Remove("Q1")
	store.Remove("Q1")
	left, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 || len(store.All()) != 0 {
		t.Errorf("%d files and %d pages left, want none", len(left), len(store.All()))
	}
}

// TestPageStoreClearsBrokenFiles checks half-written, unreadable, and
// misnamed files are removed on opening, and other files are left alone.
func TestPageStoreClearsBrokenFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	store := testPageStore(t, dir, &now)
	if err := store.Put("/movie/1-heat", "tt1", []byte("heat"), false); err != nil {
		t.Fatal(err)
	}
	whole, err := os.ReadFile(store.file("/movie/1-heat"))
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string][]byte{
		savedPageTmp + "1": []byte("half"), "bad" + savedPageExt: []byte("not gzip"),
		"wrong" + savedPageExt: whole, "notes.txt": []byte("mine"),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	store = testPageStore(t, dir, &now)
	if diff := cmp.Diff([]string{"/movie/1-heat"}, storePaths(store)); diff != "" {
		t.Errorf("pages mismatch (-want +got):\n%s", diff)
	}
	left, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 2 {
		t.Errorf("%d files left, want the page and the notes", len(left))
	}
}

// TestPageStoreNoFolder checks a folder that cannot be made is an error.
func TestPageStoreNoFolder(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := openPageStore(filepath.Join(file, "pages")); err == nil {
		t.Error("openPageStore under a file returned no error")
	}
}

// TestPageStoreKeepsBareMark checks a page saved without its pictures is still
// known as one after a restart, until a whole one replaces it.
func TestPageStoreKeepsBareMark(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "pages")
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	store := testPageStore(t, dir, &now)
	for _, bare := range []bool{true, false} {
		if err := store.Put("/place/austin-texas", "Q1", []byte("austin"), bare); err != nil {
			t.Fatal(err)
		}
		store = testPageStore(t, dir, &now)
		if page, ok := store.Find("Q1"); !ok || page.Bare != bare {
			t.Errorf("Find = %+v, %v, want bare %v", page, ok, bare)
		}
	}
}
