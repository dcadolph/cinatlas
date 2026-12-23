package gather

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/dcadolph/cinatlas/internal/fold"
	"github.com/dcadolph/cinatlas/internal/sameplace"
	"github.com/dcadolph/cinatlas/internal/wikibulk"
	"github.com/dcadolph/cinatlas/internal/wikipedia"
)

const (
	// studioNamesFile keeps the other names Wikidata records for each studio.
	studioNamesFile = "studio-names.jsonl"
	// studioClass is the class of film studios, the only places that take
	// other names. A city's other names are shared too often.
	studioClass = "Q375336"
	// studioNameMin is the fewest letters another name must have. Shorter ones
	// are abbreviations.
	studioNameMin = 5
)

// latinName matches a name written in Latin letters, the only ones an English
// article uses.
var latinName = regexp.MustCompile(`^[\p{Latin}\p{M}\p{N}\p{P}\p{Zs}]+$`)

// studioWord matches the last word of a studio's name in lowercase, as some
// records write it.
var studioWord = regexp.MustCompile(` studios?$`)

// plainWords are the words of a studio's name that say only what it is, in the
// languages the records use.
var plainWords = strings.Fields("ab and as atelier ateliers centro complex de des di du estudios estudis film films " +
	"filmstudios la of studi studio studios television the tv")

// loadStudioNames returns the other names of each of the places that is a film
// studio, as an article may write them. A name that is only part of
// today's name is left out, and so is one another place has, unless the hand
// list says that place is the same one.
func (g *gatherer) loadStudioNames(ctx context.Context, items []string,
	places map[string]place) (map[string][]string, error) {
	recorded, err := load(ctx, g, studioNamesFile, "studio names", placeBatch, items, g.askStudioNames)
	if err != nil {
		return nil, err
	}
	bearers := map[string]map[string]bool{}
	bear := func(name, item string) {
		key := fold.Name(name)
		if bearers[key] == nil {
			bearers[key] = map[string]bool{}
		}
		bearers[key][item] = true
	}
	for item, p := range places {
		bear(p.Label, item)
	}
	for item, names := range recorded {
		for _, name := range names {
			bear(name, item)
		}
	}
	for _, p := range sameplace.All() {
		if names := recorded[p.Stays]; len(names) > 0 && !slices.Contains(names, p.Names[0]) {
			recorded[p.Stays] = append(slices.Clone(names), p.Names[0])
		}
	}
	out := map[string][]string{}
	for _, item := range slices.Sorted(maps.Keys(recorded)) {
		label := places[item].Label
		for _, name := range recorded[item] {
			if name == label || partOf(name, label) || len(bearers[fold.Name(name)]) > 1 {
				continue
			}
			name = studioWord.ReplaceAllStringFunc(name, func(word string) string { return " S" + word[2:] })
			if !slices.Contains(out[item], name) {
				out[item] = append(out[item], name)
			}
		}
	}
	return out, nil
}

// partOf reports whether name is only some of the words of label, in a row, as
// Pinewood is of Pinewood Studios.
func partOf(name, label string) bool {
	short, long := fold.Name(name), fold.Name(label)
	return short != long && strings.Contains(" "+long+" ", " "+short+" ")
}

// alsoName returns the name a page shows beside today's, given the other names
// an article uses, or "" for none. Wikidata does not say which name came first,
// so a name counts only when it has a word of its own: Leavesden Studios may be
// today's name cut short, where Fox Studios Australia is not. An article that
// also uses one without such a word needs none beside it.
func alsoName(names []string, label string) string {
	today := strings.Fields(fold.Name(label))
	for _, name := range names {
		if !slices.ContainsFunc(strings.Fields(fold.Name(name)), func(word string) bool {
			return !slices.Contains(today, word) && !slices.Contains(plainWords, word)
		}) {
			return ""
		}
	}
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

// usedNames returns the names in names that an article puts the shoot at.
func usedNames(text string, names []string) []string {
	var used []string
	for _, name := range names {
		if wikipedia.ShotAtName(text, name) {
			used = append(used, name)
		}
	}
	return used
}

// askStudioNames asks Wikidata for every name of the studios in one batch, and
// leaves out those that another filming location has. A place that is no studio
// has none.
func (g *gatherer) askStudioNames(ctx context.Context, batch []string) (map[string][]string, error) {
	got := make(map[string][]string, len(batch))
	for _, item := range batch {
		got[item] = nil
	}
	var values strings.Builder
	seen := map[string]bool{}
	err := g.ask(ctx, []question{{
		text: `SELECT DISTINCT ?x ?n (LANG(?n) AS ?g) WHERE { VALUES ?x { ` + entities(batch) + ` }
  ?x wdt:P31/wdt:P279* wd:` + studioClass + ` . { ?x rdfs:label ?n } UNION { ?x skos:altLabel ?n } UNION
  { ?x wdt:P1448 ?n } UNION { ?x wdt:P2561 ?n } }`,
		add: func(item string, row map[string]string) {
			name := row["n"]
			if len(name) < studioNameMin || !latinName.MatchString(name) {
				return
			}
			if !slices.Contains(got[item], name) {
				got[item] = append(got[item], name)
				slices.Sort(got[item])
			}
			for _, lang := range []string{"en", "mul", row["g"]} {
				if value := fmt.Sprintf("(wd:%s %q@%s) ", item, name, lang); lang != "" && !seen[value] {
					seen[value] = true
					values.WriteString(value)
				}
			}
		},
	}})
	if err != nil || values.Len() == 0 {
		return got, err
	}
	// The hint keeps the order written, from the names to what bears them.
	return got, g.ask(ctx, []question{{
		text: `SELECT DISTINCT ?x ?n ?y WHERE { hint:Query hint:optimizer "None" .
  VALUES (?x ?n) { ` + values.String() + `}
  { ?y rdfs:label ?n } UNION { ?y skos:altLabel ?n } FILTER(?y != ?x) FILTER EXISTS { ?film wdt:P915 ?y } }`,
		add: func(item string, row map[string]string) {
			if wikibulk.ItemID(row["y"]) != item {
				got[item] = slices.DeleteFunc(got[item], func(name string) bool { return name == row["n"] })
			}
		},
	}})
}
