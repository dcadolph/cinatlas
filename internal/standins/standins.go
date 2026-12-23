// Package standins holds the proven stand-ins: the titles whose own article
// says a filming place played another place of the story, and the few read by
// hand. `cinatlas standins` writes the data and the site only reads it, so
// nothing is ever proven while a visitor waits.
package standins

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"sync"

	"github.com/dcadolph/cinatlas/internal/fold"
	"github.com/dcadolph/cinatlas/internal/jsonutil"
	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/sameplace"
)

//go:embed standins.json
var embedded []byte

// Data is the stand-in file's content.
type Data struct {
	// Places lists every place an entry names and every place that holds one,
	// by item id.
	Places []Place `json:"places"`
	// Entries lists the proven pairs by title.
	Entries []Entry `json:"entries"`
}

// Place is a filming place, a story place, or a place that holds one.
type Place struct {
	// Item is the Wikidata item id.
	Item string `json:"item"`
	// Name is the place's name as a page shows it.
	Name string `json:"name"`
	// Aliases are the other names a search may use.
	Aliases []string `json:"aliases,omitempty"`
	// Lat is the latitude in decimal degrees.
	Lat float64 `json:"lat,omitempty"`
	// Lon is the longitude in decimal degrees.
	Lon float64 `json:"lon,omitempty"`
	// Within lists the items of the places that hold this one.
	Within []string `json:"within,omitempty"`
}

// Entry is one title whose filming place is proven to have played a place of
// its story.
type Entry struct {
	// IMDBID is the title's IMDB id.
	IMDBID string `json:"imdb"`
	// Media is model.MediaTV for a series, empty for a film.
	Media string `json:"media,omitempty"`
	// TMDBID is the title's TMDB id within its medium.
	TMDBID int `json:"tmdb"`
	// Title is the title's name.
	Title string `json:"title"`
	// Year is the release year, zero when unknown.
	Year int `json:"year,omitempty"`
	// Votes counts the title's TMDB votes, which rank it by fame.
	Votes int `json:"votes,omitempty"`
	// Poster is the poster image's address, empty when there is none.
	Poster string `json:"poster,omitempty"`
	// Shot is the item id of the place the camera was at.
	Shot string `json:"shot"`
	// Story is the item id of the place it played.
	Story string `json:"story"`
	// StoryName is the name to show for the story place when it is a made-up
	// one, empty for the place's own.
	StoryName string `json:"story_name,omitempty"`
	// Article links the article that proves it.
	Article string `json:"article"`
	// Leads marks a pair that may sum the title up: the story place is a main
	// setting, and it was mostly shot at the filming place.
	Leads bool `json:"leads,omitempty"`
}

// Pair is an entry with its two places looked up.
type Pair struct {
	Entry
	// ShotPlace is the place the camera was at.
	ShotPlace Place
	// StoryPlace is the place it played.
	StoryPlace Place
	// KM is the great-circle distance between the two.
	KM float64
}

// Set answers questions about the stand-in data. It is safe for concurrent
// use, and callers must not change what it returns.
type Set struct {
	// pairs lists every pair, most voted title first.
	pairs []Pair
	// places maps an item id to its place.
	places map[string]Place
	// byTitle maps an IMDB id to the positions of its pairs.
	byTitle map[string][]int
	// names maps a folded name to the items that carry it as their name.
	names map[string][]string
	// aliases maps a folded name to the items that carry it as an alias.
	aliases map[string][]string
}

// Default returns the stand-ins built into the program. The data is checked
// by the tests, so data that does not parse is a developer error.
var Default = sync.OnceValue(func() *Set {
	set, err := Parse(embedded)
	if err != nil {
		panic(err)
	}
	return set
})

// Parse reads a stand-in file. It refuses an unknown key, a place listed
// twice, and an entry that lacks an id or names a place the file does not
// locate.
func Parse(raw []byte) (*Set, error) {
	var data Data
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&data); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrParse, err)
	}
	return New(data)
}

// New indexes data, with the checks Parse makes.
func New(data Data) (*Set, error) {
	data = onePlace(data)
	s := &Set{
		pairs: make([]Pair, 0, len(data.Entries)), places: make(map[string]Place, len(data.Places)),
		byTitle: map[string][]int{}, names: map[string][]string{}, aliases: map[string][]string{},
	}
	for _, p := range data.Places {
		if _, twice := s.places[p.Item]; twice || p.Item == "" || p.Name == "" {
			return nil, fmt.Errorf("%w: place %q %q is nameless or listed twice", ErrParse, p.Item, p.Name)
		}
		s.places[p.Item] = p
		key := fold.Name(p.Name)
		s.names[key] = append(s.names[key], p.Item)
		for _, alias := range p.Aliases {
			if a := fold.Name(alias); a != "" && a != key && !slices.Contains(s.aliases[a], p.Item) {
				s.aliases[a] = append(s.aliases[a], p.Item)
			}
		}
	}
	for _, e := range data.Entries {
		shot, story := s.places[e.Shot], s.places[e.Story]
		if e.IMDBID == "" || e.TMDBID == 0 || e.Title == "" || !shot.located() || !story.located() {
			return nil, fmt.Errorf("%w: entry %q %q is missing an id, a title, or a located place",
				ErrParse, e.IMDBID, e.Title)
		}
		if e.StoryName != "" {
			story.Name = e.StoryName
		}
		s.pairs = append(s.pairs, Pair{Entry: e, ShotPlace: shot, StoryPlace: story,
			KM: model.DistanceKM(shot.Lat, shot.Lon, story.Lat, story.Lon)})
	}
	sort.SliceStable(s.pairs, func(i, j int) bool { return s.pairs[i].Votes > s.pairs[j].Votes })
	for i, p := range s.pairs {
		s.byTitle[p.IMDBID] = append(s.byTitle[p.IMDBID], i)
	}
	return s, nil
}

// onePlace returns data with each second record of one place folded into the
// record that stays, whose aliases then take in the other's names.
func onePlace(data Data) Data {
	places := make([]Place, 0, len(data.Places))
	for _, p := range data.Places {
		if pair, ok := sameplace.Find(p.Item); ok {
			names := append([]string{p.Name}, p.Aliases...)
			if at := slices.IndexFunc(data.Places, func(o Place) bool { return o.Item == pair.Stays }); at >= 0 {
				continue
			}
			p.Item, p.Name, p.Lat, p.Lon, p.Aliases = pair.Stays, pair.Name, pair.Lat, pair.Lon, names
		}
		for _, pair := range sameplace.All() {
			at := slices.IndexFunc(data.Places, func(o Place) bool { return o.Item == pair.Goes })
			if p.Item == pair.Stays && at >= 0 && !slices.Contains(p.Aliases, data.Places[at].Name) {
				p.Aliases = slices.Concat(p.Aliases, []string{data.Places[at].Name}, data.Places[at].Aliases)
			}
		}
		places = append(places, p)
	}
	entries := make([]Entry, 0, len(data.Entries))
	for _, e := range data.Entries {
		e.Shot, e.Story = sameplace.Of(e.Shot), sameplace.Of(e.Story)
		if !slices.ContainsFunc(entries, func(o Entry) bool {
			return o.IMDBID == e.IMDBID && o.Shot == e.Shot && o.Story == e.Story && o.IMDBID != "" && o.StoryName == e.StoryName
		}) {
			entries = append(entries, e)
		}
	}
	return Data{Places: places, Entries: entries}
}

// Encode writes data as a stand-in file, sorted so that a rebuild changes
// only the lines whose facts changed.
func Encode(data Data) ([]byte, error) {
	data.Places, data.Entries = slices.Clone(data.Places), slices.Clone(data.Entries)
	sort.Slice(data.Places, func(i, j int) bool { return data.Places[i].Item < data.Places[j].Item })
	sort.Slice(data.Entries, func(i, j int) bool {
		a, b := data.Entries[i], data.Entries[j]
		if a.IMDBID != b.IMDBID {
			return a.IMDBID < b.IMDBID
		}
		if a.Shot != b.Shot {
			return a.Shot < b.Shot
		}
		return a.Story < b.Story
	})
	raw, err := jsonutil.Marshal(data, true)
	if err != nil {
		return nil, fmt.Errorf("encode stand-ins: %w", err)
	}
	return append(raw, '\n'), nil
}

// located reports whether the place has coordinates.
func (p Place) located() bool {
	return p.Lat != 0 || p.Lon != 0
}

// in reports whether the place is one of items or sits inside one.
func (p Place) in(items []string) bool {
	return slices.Contains(items, p.Item) || slices.ContainsFunc(p.Within, func(holder string) bool {
		return slices.Contains(items, holder)
	})
}

// All returns every pair, most voted title first.
func (s *Set) All() []Pair {
	return s.pairs
}

// For returns a title's pairs.
func (s *Set) For(imdbID string) []Pair {
	at := s.byTitle[imdbID]
	out := make([]Pair, len(at))
	for i, n := range at {
		out[i] = s.pairs[n]
	}
	return out
}

// Find returns the items a name means: those that carry it as their name, or
// failing that as an alias.
func (s *Set) Find(name string) []string {
	key := fold.Name(name)
	if items := s.names[key]; len(items) > 0 {
		return items
	}
	return s.aliases[key]
}

// ShotAt returns the pairs filmed at or inside any of items, most voted title
// first: what those places have pretended to be.
func (s *Set) ShotAt(items ...string) []Pair {
	return s.filter(func(p Pair) bool { return p.ShotPlace.in(items) })
}

// StoryAt returns the pairs whose story place is any of items or inside one,
// most voted title first: what has pretended to be those places.
func (s *Set) StoryAt(items ...string) []Pair {
	return s.filter(func(p Pair) bool { return p.StoryPlace.in(items) })
}

// filter returns the pairs keep accepts, in order.
func (s *Set) filter(keep func(Pair) bool) []Pair {
	var out []Pair
	for _, p := range s.pairs {
		if keep(p) {
			out = append(out, p)
		}
	}
	return out
}
