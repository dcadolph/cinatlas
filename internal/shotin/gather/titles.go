package gather

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/dcadolph/cinatlas/internal/wikibulk"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

const (
	// titlesFile keeps what Wikidata knows of each article's subject.
	titlesFile = "titles.jsonl"
	// titleBatch is how many subjects one query asks about.
	titleBatch = 250
)

// The classes that tell a film or a series from everything else a category
// may hold.
const (
	// filmClass is the class of films.
	filmClass = "Q11424"
	// showClass is the class of television programs.
	showClass = "Q15416"
	// episodeClass is the class of episodes.
	episodeClass = "Q1983062"
	// seasonClass is the class of television seasons.
	seasonClass = "Q3464665"
)

// title is what Wikidata knows of one article's subject.
type title struct {
	// IMDBID is the IMDB title id, empty when there is none.
	IMDBID string `json:"imdb,omitempty"`
	// Label is the English name, or the one shared by every language.
	Label string `json:"label,omitempty"`
	// Links counts the subject's Wikimedia pages.
	Links int `json:"links,omitempty"`
	// Released is the first release year.
	Released int `json:"released,omitempty"`
	// Started is the year a series began.
	Started int `json:"started,omitempty"`
	// Classes lists which of the classes above the subject belongs to.
	Classes []string `json:"classes,omitempty"`
	// Animated marks an animated title.
	Animated bool `json:"animated,omitempty"`
	// Mixed marks a title that is part live action.
	Mixed bool `json:"mixed,omitempty"`
}

// year returns the year the title is known by.
func (t title) year() int {
	if t.Started != 0 && slices.Contains(t.Classes, showClass) {
		return t.Started
	}
	return t.Released
}

// skip returns why a subject is not a title the data can hold, or "".
func (t title) skip() string {
	switch {
	case slices.Contains(t.Classes, episodeClass) || slices.Contains(t.Classes, seasonClass):
		return "episode or season"
	case !slices.Contains(t.Classes, filmClass) && !slices.Contains(t.Classes, showClass):
		return "not a film or series"
	case t.Animated && !t.Mixed:
		return "animated"
	case t.IMDBID == "":
		return "no IMDB id"
	}
	return ""
}

// loadTitles returns what Wikidata knows of every item in items.
func (g *gatherer) loadTitles(ctx context.Context, items []string) (map[string]title, error) {
	return load(ctx, g, titlesFile, "titles", titleBatch, items, g.askTitles)
}

// askTitles asks Wikidata about one batch of subjects.
func (g *gatherer) askTitles(ctx context.Context, batch []string) (map[string]title, error) {
	got := make(map[string]title, len(batch))
	for _, item := range batch {
		got[item] = title{}
	}
	values := "VALUES ?x { " + entities(batch) + " } "
	err := g.ask(ctx, []question{{
		text: `SELECT ?x ?i ?n ?l ?m WHERE { ` + values + `
  ?x wikibase:sitelinks ?n . OPTIONAL { ?x wdt:P345 ?i }
  OPTIONAL { ?x rdfs:label ?l FILTER(LANG(?l) = "en") } OPTIONAL { ?x rdfs:label ?m FILTER(LANG(?m) = "mul") } }`,
		add: func(item string, row map[string]string) {
			t := got[item]
			if t.Label = row["l"]; t.Label == "" {
				t.Label = row["m"]
			}
			t.Links, _ = strconv.Atoi(row["n"])
			if id := row["i"]; strings.HasPrefix(id, "tt") && (t.IMDBID == "" || id < t.IMDBID) {
				t.IMDBID = id
			}
			got[item] = t
		},
	}, {
		text: `SELECT ?x (MIN(YEAR(?r)) AS ?y) (MIN(YEAR(?s)) AS ?z) WHERE { ` + values + `
  OPTIONAL { ?x wdt:P577 ?r } OPTIONAL { ?x wdt:P580 ?s } } GROUP BY ?x`,
		add: func(item string, row map[string]string) {
			t := got[item]
			t.Released, _ = strconv.Atoi(row["y"])
			t.Started, _ = strconv.Atoi(row["z"])
			got[item] = t
		},
	}, {
		text: `SELECT DISTINCT ?x ?k WHERE { ` + values + `VALUES ?k { ` +
			entities([]string{filmClass, showClass, episodeClass, seasonClass}) + ` } ?x wdt:P31/wdt:P279* ?k }`,
		add: func(item string, row map[string]string) {
			t := got[item]
			t.Classes = append(t.Classes, wikibulk.ItemID(row["k"]))
			slices.Sort(t.Classes)
			got[item] = t
		},
	}, {
		text: `SELECT DISTINCT ?x ?a ?b WHERE { ` + values + `
  { VALUES ?a { ` + wikidata.AnimatedKinds + ` } ?x wdt:P31|wdt:P136 ?a }
  UNION { VALUES ?b { ` + wikidata.MixedKind + ` } ?x wdt:P31|wdt:P136 ?b }
  UNION { VALUES ?b { ` + wikidata.Rotoscoping + ` } ?x wdt:P2079 ?b } }`,
		add: func(item string, row map[string]string) {
			t := got[item]
			t.Animated = t.Animated || row["a"] != ""
			t.Mixed = t.Mixed || row["b"] != ""
			got[item] = t
		},
	}})
	return got, err
}

// question is one query about a batch of items, each row naming its item as
// ?x.
type question struct {
	// text is the query.
	text string
	// add folds one row into what is known of its item.
	add func(item string, row map[string]string)
}

// ask sends each question in turn.
func (g *gatherer) ask(ctx context.Context, questions []question) error {
	for _, q := range questions {
		rows, err := g.source.Rows(ctx, q.text)
		if err != nil {
			return err
		}
		for _, row := range rows {
			q.add(wikibulk.ItemID(row["x"]), row)
		}
	}
	return nil
}

// load returns a stage's answers about items, asking for the ones its journal
// lacks a batch at a time.
func load[T any](ctx context.Context, g *gatherer, file, what string, size int, items []string,
	ask func(context.Context, []string) (map[string]T, error)) (map[string]T, error) {
	saved, err := openJournal[T](g.Dir, file)
	if err != nil {
		return nil, err
	}
	need := saved.lacks(items)
	done := 0
	for batch := range slices.Chunk(need, size) {
		got, err := ask(ctx, batch)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
		if err := saved.add(got); err != nil {
			return nil, err
		}
		done += len(batch)
		g.Progress(fmt.Sprintf("%s: %d of %d", what, done, len(need)))
		if err := g.source.Sleep(ctx, wikibulk.Gap); err != nil {
			return nil, err
		}
	}
	return saved.have, nil
}
