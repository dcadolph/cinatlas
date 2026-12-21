package wikidata

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/dcadolph/cinatlas/internal/logutil"
)

// namedBatch is how many article titles one named-place lookup asks about.
const namedBatch = 300

// pairKey names one title item and one filming spot item.
func pairKey(film, spot string) string {
	return film + "|" + spot
}

// dropCheck is one pair of title and spot waiting on the article check.
type dropCheck struct {
	// key is the pair's pairKey.
	key string
	// spot is the spot item.
	spot string
	// animated reports whether the title is animated.
	animated bool
}

// dropTally counts how the checked pairs came out, for the log.
type dropTally struct {
	// doubtful counts set-only pairs of live-action titles.
	doubtful int
	// nonfiction counts set-only or animated pairs of documentaries, kept.
	nonfiction int
	// noArticle counts pairs whose title has no article to read.
	noArticle int
	// inside counts pairs kept because the article names a place inside them.
	inside int
	// around counts pairs kept because the article names a place around them
	// and none inside.
	around int
	// unnamed counts pairs kept because the article names no filming place
	// it can place.
	unnamed int
	// unknown counts pairs kept because their article could not be read.
	unknown int
}

// decideDrops returns the reason each left-out pair of title item and spot
// item is left out, keyed by pairKey. A place of an animated title, and a
// place that is the story's setting or contains it, is checked against the
// title's article: its English one, or else its one in the title's own
// language. A documentary skips the check. An animated title keeps only a
// place the article puts the shoot at or names a place inside. A set-only
// pair of a live-action title drops only on positive evidence: the article
// names filming places, and none of them is the spot, inside it, or around
// it. It stays with no article to read, with an article that could not be
// read, and with one that names no filming place it can place.
func (a *Atlas) decideDrops(ctx context.Context, p *atlasPulls) map[string]string {
	log := logutil.FromContext(ctx)
	animated := itemSet(p.animated, "film")
	nonfiction := itemSet(p.nonfiction, "film")
	settings := map[string][]string{}
	for _, row := range p.settings.Results.Bindings {
		film := itemID(row["film"].Value)
		settings[film] = append(settings[film], itemID(row["set"].Value))
	}
	within := ancestryOf(p.settingAncestry, "set")
	spotWithin := ancestryOf(p.ancestry, "spot")
	articles := map[string]SetClaim{}
	for _, row := range p.articles.Results.Bindings {
		articles[itemID(row["film"].Value)] = SetClaim{Article: pageTitle(row["article"].Value)}
	}
	for _, row := range p.ownArticles.Results.Bindings {
		film := itemID(row["film"].Value)
		if _, ok := articles[film]; ok {
			continue
		}
		if wiki, title, ok := wikipediaArticle(row["article"].Value); ok {
			articles[film] = SetClaim{Article: title, Wiki: wiki}
		}
	}
	spotArticles := map[string]string{}
	for _, row := range p.spotArticles.Results.Bindings {
		spotArticles[itemID(row["spot"].Value)] = pageTitle(row["article"].Value)
	}
	spotLabels := labelsOf(p.spotLabels, "spot", "spotLabel")

	drops := map[string]string{}
	var tally dropTally
	var claims []SetClaim
	var checks []dropCheck
	seen := map[string]bool{}
	for _, row := range p.films.Results.Bindings {
		film, spot := itemID(row["film"].Value), itemID(row["spot"].Value)
		key := pairKey(film, spot)
		if seen[key] {
			continue
		}
		seen[key] = true
		anim := animated[film]
		if !anim && !setOnly(spot, settings[film], within) {
			continue
		}
		if nonfiction[film] {
			tally.nonfiction++
			continue
		}
		if !anim {
			tally.doubtful++
		}
		claim, ok := articles[film]
		if !ok {
			if anim {
				drops[key] = DropAnimated
			} else {
				tally.noArticle++
			}
			continue
		}
		claim.Place, claim.Label = spotArticles[spot], readableLabel(spotLabels[spot])
		claims = append(claims, claim)
		checks = append(checks, dropCheck{key: key, spot: spot, animated: anim})
	}

	verdicts := make([]SetVerdict, len(claims))
	if a.backer != nil && len(claims) > 0 {
		got, err := a.backer.Backed(ctx, claims)
		if err != nil {
			log.Warn("atlas article check incomplete", "err", err)
		}
		copy(verdicts, got)
	}
	var titles []string
	for _, v := range verdicts {
		if v.Known && !v.Backed {
			titles = append(titles, v.Named...)
		}
	}
	named, err := a.placesNamed(ctx, titles)
	if err != nil {
		log.Warn("atlas named places incomplete: keeping the pairs that name any", "err", err)
	}

	for i, check := range checks {
		v := verdicts[i]
		if v.Backed {
			continue
		}
		inside, around, elsewhere := false, false, false
		for _, title := range v.Named {
			place, ok := named[normalTitle(title)]
			switch {
			case !ok:
			case place.item == check.spot || slices.Contains(place.within, check.spot):
				inside = true
			case slices.Contains(spotWithin[check.spot], place.item):
				around = true
			default:
				elsewhere = true
			}
		}
		switch {
		case inside:
			tally.inside++
		case check.animated:
			drops[check.key] = DropAnimated
		case !v.Known || err != nil && len(v.Named) > 0:
			tally.unknown++
		case around:
			tally.around++
		case !elsewhere:
			tally.unnamed++
		default:
			drops[check.key] = DropSet
		}
	}
	log.Info("atlas places checked", "doubtful", tally.doubtful, "articles_read", len(claims),
		"nonfiction_kept", tally.nonfiction, "no_article", tally.noArticle, "inside_kept", tally.inside,
		"around_kept", tally.around, "unnamed_kept", tally.unnamed, "unread_kept", tally.unknown, "dropped", len(drops))
	return drops
}

// namedPlace is a place an article names, as Wikidata knows it.
type namedPlace struct {
	// item is the place's item id.
	item string
	// within lists every place it lies within, itself and its country
	// included.
	within []string
}

// placesNamed looks up the Wikidata item of each English article title that
// is a place, one with coordinates, and every place it lies within, keyed by
// the title in normalTitle form. A person, company, or event an article
// links near the shoot is no place and is left out. A
// failed batch leaves its titles out and the lookup goes on, and the
// failures come back joined.
func (a *Atlas) placesNamed(ctx context.Context, titles []string) (map[string]namedPlace, error) {
	unique := map[string]bool{}
	for _, t := range titles {
		if t = normalTitle(t); t != "" {
			unique[t] = true
		}
	}
	all := make([]string, 0, len(unique))
	for t := range unique {
		all = append(all, t)
	}
	slices.Sort(all)

	places := map[string]namedPlace{}
	var errs []error
	for start := 0; start < len(all); start += namedBatch {
		if err := ctx.Err(); err != nil {
			return places, err
		}
		batch := all[start:min(len(all), start+namedBatch)]
		var b strings.Builder
		for _, t := range batch {
			b.WriteString(` "`)
			b.WriteString(strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(t))
			b.WriteString(`"@en`)
		}
		query := `SELECT ?title ?item ?anc WHERE {
  VALUES ?title {` + b.String() + ` }
  ?article schema:name ?title ; schema:isPartOf <https://en.wikipedia.org/> ; schema:about ?item .
  FILTER EXISTS { ?item wdt:P625 [] . }
  { ?item wdt:P131* ?anc . } UNION { ?item wdt:P17 ?anc . }
}`
		var out sparqlResponse
		if err := a.query(ctx, query, &out); err != nil {
			errs = append(errs, err)
			continue
		}
		for _, row := range out.Results.Bindings {
			title := row["title"].Value
			place := places[title]
			place.item = itemID(row["item"].Value)
			if anc := itemID(row["anc"].Value); !slices.Contains(place.within, anc) {
				place.within = append(place.within, anc)
			}
			places[title] = place
		}
	}
	return places, errors.Join(errs...)
}

// normalTitle writes an article title the way Wikipedia stores it: spaces
// for underscores, single spaces, and a capital first letter.
func normalTitle(title string) string {
	title = strings.Join(strings.Fields(strings.ReplaceAll(title, "_", " ")), " ")
	r, size := utf8.DecodeRuneInString(title)
	if size == 0 {
		return ""
	}
	return string(unicode.ToUpper(r)) + title[size:]
}

// wikipediaArticle returns the language code and title of a Wikipedia
// article link, such as "fr" and "Les Misérables" for a French article, and
// whether the link is one. Links to other Wikimedia sites are not.
func wikipediaArticle(link string) (string, string, bool) {
	u, err := url.Parse(link)
	if err != nil {
		return "", "", false
	}
	wiki, ok := strings.CutSuffix(u.Host, ".wikipedia.org")
	if !ok || wiki == "" || strings.Contains(wiki, ".") {
		return "", "", false
	}
	title := strings.ReplaceAll(strings.TrimPrefix(u.Path, "/wiki/"), "_", " ")
	return wiki, title, title != ""
}

// itemSet returns the item ids a pull's variable holds.
func itemSet(r sparqlResponse, variable string) map[string]bool {
	set := map[string]bool{}
	for _, row := range r.Results.Bindings {
		set[itemID(row[variable].Value)] = true
	}
	return set
}

// ancestryOf maps each item a pull's variable holds to the places it lies
// within, from rows of that variable and ?anc.
func ancestryOf(r sparqlResponse, variable string) map[string][]string {
	within := map[string][]string{}
	for _, row := range r.Results.Bindings {
		item := itemID(row[variable].Value)
		within[item] = append(within[item], itemID(row["anc"].Value))
	}
	return within
}

// pageTitle returns the article title a Wikipedia link names, with spaces
// as the article's own links write it.
func pageTitle(link string) string {
	return strings.ReplaceAll(articleTitle(link), "_", " ")
}

// setOnly reports whether a filming spot is one of the story settings or
// contains one.
func setOnly(spot string, settings []string, within map[string][]string) bool {
	for _, set := range settings {
		if set == spot || slices.Contains(within[set], spot) {
			return true
		}
	}
	return false
}
