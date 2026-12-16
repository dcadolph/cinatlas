package sin

import (
	_ "embed"
	"fmt"

	"github.com/BurntSushi/toml"
)

// overridesTOML is the hand-kept list of films TMDB under-tags.
//
//go:embed heat-overrides.toml
var overridesTOML string

// Override is one hand-kept entry adding heat to a film TMDB under-tags.
type Override struct {
	// TMDBID is the film's TMDB id.
	TMDBID int `toml:"tmdb_id"`
	// Title names the film, for the people who keep the list.
	Title string `toml:"title"`
	// Points is the heat added to the film's score, 1 to 5.
	Points int `toml:"points"`
	// Reason says in one line why the film needs the points.
	Reason string `toml:"reason"`
}

// overrideFile is the wire shape of heat-overrides.toml.
type overrideFile struct {
	// Films are the entries in file order.
	Films []Override `toml:"film"`
}

// overrides maps TMDB ids to their hand-kept entries. A bad embedded list is a
// developer error, so it panics at startup.
var overrides = mustParseOverrides(overridesTOML)

// mustParseOverrides parses and checks the hand list, panicking on any error.
func mustParseOverrides(text string) map[int]Override {
	parsed, err := parseOverrides(text)
	if err != nil {
		panic(err)
	}
	return parsed
}

// parseOverrides parses the hand list and checks every entry has an id, a
// title, a reason, points from 1 to 5, and no duplicate id.
func parseOverrides(text string) (map[int]Override, error) {
	var file overrideFile
	if _, err := toml.Decode(text, &file); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrOverrides, err)
	}
	parsed := make(map[int]Override, len(file.Films))
	for _, o := range file.Films {
		switch {
		case o.TMDBID <= 0:
			return nil, fmt.Errorf("%w: %q has no tmdb id", ErrOverrides, o.Title)
		case o.Title == "" || o.Reason == "":
			return nil, fmt.Errorf("%w: id %d needs a title and a reason", ErrOverrides, o.TMDBID)
		case o.Points < 1 || o.Points > 5:
			return nil, fmt.Errorf("%w: %q has %d points, want 1 to 5", ErrOverrides, o.Title, o.Points)
		}
		if _, dup := parsed[o.TMDBID]; dup {
			return nil, fmt.Errorf("%w: id %d listed twice", ErrOverrides, o.TMDBID)
		}
		parsed[o.TMDBID] = o
	}
	return parsed, nil
}
