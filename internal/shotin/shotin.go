// Package shotin holds the filming places English Wikipedia's "shot in"
// categories record. `cinatlas shotin` writes the data and the site only
// reads it, one line at a time, so the walk through the categories never runs
// on the server.
package shotin

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"
)

//go:embed shotin.jsonl.gz
var embedded []byte

// Header is the data file's first line.
type Header struct {
	// Built is when the categories were read.
	Built time.Time `json:"built"`
	// Places lists every place a source names.
	Places []Place `json:"places"`
	// Sources lists the categories, each for one place.
	Sources []Source `json:"sources"`
}

// Place is a filming place.
type Place struct {
	// Item is the Wikidata item id.
	Item string `json:"q"`
	// Name is the place's name as a page shows it.
	Name string `json:"n"`
	// Lat is the latitude in decimal degrees.
	Lat float64 `json:"lat"`
	// Lon is the longitude in decimal degrees.
	Lon float64 `json:"lon"`
	// Wide marks a place too large to pin to a spot, such as a state.
	Wide bool `json:"w,omitempty"`
	// Within lists the items of the places that hold this one.
	Within []string `json:"in,omitempty"`
	// Kinds lists the items of what the place is, such as a borough.
	Kinds []string `json:"k,omitempty"`
}

// Source is one category and the place it is about.
type Source struct {
	// Place indexes Header.Places.
	Place int32 `json:"p"`
	// Category is the category's name, without the "Category:" part.
	Category string `json:"c"`
}

// Backing says whether a title's article agrees with a category.
type Backing int8

const (
	// Backed is a place the article's text agrees the title was shot at.
	Backed Backing = iota
	// Silent is a place the article says nothing of, so only the category
	// records it.
	Silent
	// Elsewhere is a place the article says nothing of while it does agree with
	// another of the title's categories.
	Elsewhere
)

// Title is one title and the categories that say where it was shot, each
// line of the data file after the first.
type Title struct {
	// IMDBID is the title's IMDB id.
	IMDBID string `json:"i"`
	// Name is the title's name.
	Name string `json:"t"`
	// Year is the first release year, zero when unknown.
	Year int `json:"y,omitempty"`
	// Links counts the title's Wikimedia pages, which rank it by fame.
	Links int `json:"l,omitempty"`
	// Sources indexes Header.Sources.
	Sources []int32 `json:"s"`
	// Backing says what the title's article makes of each of Sources, in their
	// order. It is empty when the article backs them all.
	Backing []Backing `json:"b,omitempty"`
	// Then holds, by position in Sources, the earlier name the title's article
	// gives a place that has since been renamed.
	Then map[int]string `json:"n,omitempty"`
}

// BackingOf returns what the article makes of the title's source at position
// i in Sources.
func (t Title) BackingOf(i int) Backing {
	if len(t.Backing) == 0 {
		return Backed
	}
	return t.Backing[i]
}

// Link returns the category's address.
func (s Source) Link() string {
	return "https://en.wikipedia.org/wiki/Category:" + url.PathEscape(strings.ReplaceAll(s.Category, " ", "_"))
}

// Embedded returns the data built into the program.
func Embedded() io.Reader {
	return bytes.NewReader(embedded)
}

// Read reads a data file, passing its header to head and then each title to
// title, and holds one line at a time. It refuses a header or a title that
// points at a place or source the file does not list.
func Read(r io.Reader, head func(Header) error, title func(Title) error) error {
	z, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrParse, err)
	}
	dec := json.NewDecoder(bufio.NewReader(z))
	var h Header
	if err := dec.Decode(&h); err != nil {
		return fmt.Errorf("%w: header: %w", ErrParse, err)
	}
	for _, s := range h.Sources {
		if s.Place < 0 || int(s.Place) >= len(h.Places) || s.Category == "" {
			return fmt.Errorf("%w: category %q has no place", ErrParse, s.Category)
		}
	}
	if err := head(h); err != nil {
		return err
	}
	for {
		var t Title
		err := dec.Decode(&t)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%w: title: %w", ErrParse, err)
		}
		if t.IMDBID == "" || t.Name == "" || len(t.Sources) == 0 {
			return fmt.Errorf("%w: title %q %q lacks an id, a name, or a source", ErrParse, t.IMDBID, t.Name)
		}
		if len(t.Backing) != 0 && len(t.Backing) != len(t.Sources) {
			return fmt.Errorf("%w: title %s has %d sources and %d backings", ErrParse, t.IMDBID, len(t.Sources), len(t.Backing))
		}
		for _, b := range t.Backing {
			if b < Backed || b > Elsewhere {
				return fmt.Errorf("%w: title %s has backing %d", ErrParse, t.IMDBID, b)
			}
		}
		for i, then := range t.Then {
			if i < 0 || i >= len(t.Sources) || then == "" {
				return fmt.Errorf("%w: title %s has an earlier name for source %d of %d", ErrParse, t.IMDBID, i, len(t.Sources))
			}
		}
		for _, s := range t.Sources {
			if s < 0 || int(s) >= len(h.Sources) {
				return fmt.Errorf("%w: title %s names source %d of %d", ErrParse, t.IMDBID, s, len(h.Sources))
			}
		}
		if err := title(t); err != nil {
			return err
		}
	}
}

// Write writes a data file.
func Write(w io.Writer, h Header, titles []Title) error {
	z, err := gzip.NewWriterLevel(w, gzip.BestCompression)
	if err != nil {
		return fmt.Errorf("write shot-in data: %w", err)
	}
	enc := json.NewEncoder(z)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(h); err != nil {
		return fmt.Errorf("write shot-in data: %w", err)
	}
	for _, t := range titles {
		if err := enc.Encode(t); err != nil {
			return fmt.Errorf("write shot-in data: %w", err)
		}
	}
	if err := z.Close(); err != nil {
		return fmt.Errorf("write shot-in data: %w", err)
	}
	return nil
}
