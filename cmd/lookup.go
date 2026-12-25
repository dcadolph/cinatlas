package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/tmdb"
)

// resolveMovie searches for a title, then fetches full details for the top
// match: a film, or a series when tv is set. It returns the title and CodeOK,
// or nil and a non-OK code.
func resolveMovie(ctx context.Context, client *tmdb.HTTPClient, title string, tv bool) (*model.Movie, int) {
	search, fetch, kind := client.SearchMovie, client.Movie, "movie"
	if tv {
		search, fetch, kind = client.SearchShow, client.Show, "series"
	}
	results, err := search(ctx, title)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cinatlas: search failed:", err)
		return nil, CodeError
	}
	if len(results) == 0 {
		fmt.Fprintf(os.Stderr, "cinatlas: no %s found for %q\n", kind, title)
		return nil, CodeNotFound
	}
	movie, err := fetch(ctx, results[0].TMDBID)
	if err != nil {
		if errors.Is(err, tmdb.ErrNotFound) {
			fmt.Fprintf(os.Stderr, "cinatlas: TMDB no longer has the match for %q\n", title)
			return nil, CodeNotFound
		}
		fmt.Fprintln(os.Stderr, "cinatlas: fetch failed:", err)
		return nil, CodeError
	}
	return movie, CodeOK
}

// resolvePerson searches for a person, then fetches full details for the top match.
// It returns the person and CodeOK, or a nil person and a non-OK code.
func resolvePerson(ctx context.Context, client *tmdb.HTTPClient, name string) (*model.Person, int) {
	results, err := client.SearchPerson(ctx, name)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cinatlas: search failed:", err)
		return nil, CodeError
	}
	if len(results) == 0 {
		fmt.Fprintf(os.Stderr, "cinatlas: no person found for %q\n", name)
		return nil, CodeNotFound
	}
	person, err := client.Person(ctx, results[0].TMDBID)
	if err != nil {
		if errors.Is(err, tmdb.ErrNotFound) {
			fmt.Fprintf(os.Stderr, "cinatlas: TMDB no longer has the match for %q\n", name)
			return nil, CodeNotFound
		}
		fmt.Fprintln(os.Stderr, "cinatlas: fetch failed:", err)
		return nil, CodeError
	}
	return person, CodeOK
}
