package web

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// TestDropHomePages checks a page saved while the site still named private homes
// goes, and that a later copy of it and every other page stay.
func TestDropHomePages(t *testing.T) {
	t.Parallel()
	now := homesHidden.Add(-time.Hour)
	store := testPageStore(t, filepath.Join(t.TempDir(), "pages"), &now)
	put := func(path, key string) {
		t.Helper()
		if err := store.Put(path, key, []byte("page"), false); err != nil {
			t.Fatalf("Put(%s): %v", path, err)
		}
	}
	put("/tv/1396-breaking-bad", "tt1")
	put("/movie/1-heat", "tt2")
	now = homesHidden.Add(time.Hour)
	put("/movie/771-home-alone", "tt3")
	store.dropHomePages()
	if diff := cmp.Diff([]string{"/movie/1-heat", "/movie/771-home-alone"}, storePaths(store)); diff != "" {
		t.Errorf("pages mismatch (-want +got):\n%s", diff)
	}
}
