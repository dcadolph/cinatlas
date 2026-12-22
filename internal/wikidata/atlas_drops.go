package wikidata

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/dcadolph/cinatlas/internal/fold"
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
	// film is the title item.
	film string
	// spot is the spot item.
	spot string
	// animated reports whether the title is animated.
	animated bool
	// own reports a second check, against the title's own-language article,
	// whose loose names are always looked up: they can still keep the pair.
	own bool
	// contrast reports that the title's English article states it was not
	// shot at the spot.
	contrast bool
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
	// mentioned counts pairs kept because a name that can only confirm a
	// place, or a hub named for the place, puts the shoot there or around.
	mentioned int
	// unknown counts pairs kept because their article could not be read.
	unknown int
	// own counts pairs the English article spoke against, or an animated
	// title's it did not confirm, kept by the title's own-language article.
	own int
	// contrast counts pairs dropped because the English article states the
	// title was not shot there.
	contrast int
	// unconfirmed counts pairs kept unconfirmed.
	unconfirmed int
}

// finding is what one article says about a claimed filming place.
type finding int

const (
	// findUnnamed marks an article that names no filming place it can place.
	findUnnamed finding = iota
	// findUnread marks an article that could not be read, or not in full.
	findUnread
	// findBacked marks an article that puts the shoot at the place.
	findBacked
	// findInside marks an article that names a filming place inside it.
	findInside
	// findAround marks an article that names only a filming place around it.
	findAround
	// findMentioned marks an article where a name that can only confirm a
	// place, or a hub named for the place, puts the shoot there or around.
	findMentioned
	// findElsewhere marks an article whose filming places are all elsewhere,
	// the one finding that speaks against the place.
	findElsewhere
)

// decideDrops returns the reason each left-out pair of title item and spot
// item is left out, keyed by pairKey. A place of an animated title, and a
// place that is the story's setting or contains it, is checked against the
// title's article: its English one, or else its one in the title's own
// language. A pair the English one would drop is checked against the
// own-language one too, and either can keep it. A documentary skips the
// check. An animated title keeps only a place the article puts the shoot at
// or names a place inside. A live-action/animated or rotoscoped title is
// checked as a live-action one. A set-only
// pair of a live-action title drops only on positive evidence: the article
// names filming places, and none of them is the spot, inside it, or around
// it. It stays with no article to read, with an article that could not be
// read, and with one that names no filming place it can place. An airport,
// port, or station named for the place counts as inside it, and so does an
// unlinked name, or a link in another language, that is the place, inside
// it, or around it. A set-only pair the English article states a contrast
// against, and that nothing keeps, drops for good. Any other set-only pair
// the article speaks against stays, unconfirmed.
func (a *Atlas) decideDrops(ctx context.Context, p *atlasPulls) map[string]string {
	log := logutil.FromContext(ctx)
	articles := make(map[string]SetClaim, len(p.articles))
	for film, title := range p.articles {
		articles[film] = SetClaim{Article: title}
	}
	own := map[string][]SetClaim{}
	for _, o := range p.ownArticles {
		claim := SetClaim{Article: o.title, Wiki: o.wiki}
		if _, ok := articles[o.film]; !ok {
			articles[o.film] = claim
		} else if o.wiki != "en" && articles[o.film] != claim {
			own[o.film] = append(own[o.film], claim)
		}
	}

	drops := map[string]string{}
	var tally dropTally
	var claims []SetClaim
	var checks []dropCheck
	seen := map[string]bool{}
	for _, row := range p.films {
		film, spot := row.film, row.spot
		key := pairKey(film, spot)
		if seen[key] {
			continue
		}
		seen[key] = true
		anim := p.animated[film] && !p.mixed[film]
		if !anim && !setOnly(spot, p.settings[film], p.settingAncestry) {
			continue
		}
		if p.nonfiction[film] {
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
		claim.Place, claim.Label = p.spotArticles[spot], readableLabel(p.spotLabels[spot])
		claims = append(claims, claim)
		checks = append(checks, dropCheck{key: key, film: film, spot: spot, animated: anim})
	}

	var again []int
	findings, contrasts := a.judge(ctx, claims, checks, p.ancestry)
	for i, found := range findings {
		checks[i].contrast = contrasts[i]
		switch {
		case found == findInside:
			tally.inside++
		case found == findBacked:
		case checks[i].animated, found == findElsewhere, contrasts[i] && found == findUnnamed:
			again = append(again, i)
		case found == findUnread:
			tally.unknown++
		case found == findAround:
			tally.around++
		case found == findMentioned:
			tally.mentioned++
		default:
			tally.unnamed++
		}
	}
	a.checkOwn(ctx, p, claims, checks, again, own, drops, &tally)
	log.Info("atlas places checked", "doubtful", tally.doubtful, "articles_read", len(claims),
		"nonfiction_kept", tally.nonfiction, "no_article", tally.noArticle, "inside_kept", tally.inside,
		"around_kept", tally.around, "unnamed_kept", tally.unnamed, "mentioned_kept", tally.mentioned,
		"unread_kept", tally.unknown, "own_article_kept", tally.own, "unconfirmed", tally.unconfirmed,
		"contrast_dropped", tally.contrast, "flagged", len(drops))
	return drops
}

// checkOwn checks the pairs at the indexes in again against the title's
// articles in its own language, and adds to drops those that none of them
// keeps. An animated place is kept only by an article that confirms it. A
// set-only place is kept by any article that names a filming place at,
// inside, or around it, by one that could not be read, and when the pull of
// own-language articles failed, since what they say is then unknown, though
// one the English article states a contrast against is then unconfirmed. A
// set-only place none of them keeps drops on a stated contrast and is
// unconfirmed otherwise.
func (a *Atlas) checkOwn(ctx context.Context, p *atlasPulls, claims []SetClaim, checks []dropCheck, again []int,
	own map[string][]SetClaim, drops map[string]string, tally *dropTally) {
	var ownClaims []SetClaim
	var ownChecks []dropCheck
	for _, i := range again {
		for _, claim := range own[checks[i].film] {
			claim.Place, claim.Label = claims[i].Place, claims[i].Label
			ownClaims = append(ownClaims, claim)
			check := checks[i]
			check.own = true
			ownChecks = append(ownChecks, check)
		}
	}
	kept := map[string]bool{}
	findings, _ := a.judge(ctx, ownClaims, ownChecks, p.ancestry)
	for i, found := range findings {
		confirmed := found == findBacked || found == findInside
		open := found != findElsewhere && found != findUnnamed
		if confirmed || !ownChecks[i].animated && open {
			kept[ownChecks[i].key] = true
		}
	}
	for _, i := range again {
		check := checks[i]
		switch {
		case kept[check.key]:
			tally.own++
		case check.animated:
			drops[check.key] = DropAnimated
		case p.ownArticlesFailed && check.contrast:
			drops[check.key] = DropSet
			tally.unconfirmed++
		case p.ownArticlesFailed:
			tally.unknown++
		case check.contrast:
			drops[check.key] = DropContrast
			tally.contrast++
		default:
			drops[check.key] = DropSet
			tally.unconfirmed++
		}
	}
}

// judge returns what each claim's article says about its place, in order,
// and whether it states a contrast against the place that nothing in it
// outweighs. Named places are looked up together, and the names that can
// only confirm a place only for the claims every named place speaks against
// or a contrast is stated against. A name the article says the title was
// filmed at instead states a contrast only when it is a place, and only
// when no name it gives is at, inside, or around the claimed place.
func (a *Atlas) judge(ctx context.Context, claims []SetClaim, checks []dropCheck,
	spotWithin map[string][]string) ([]finding, []bool) {
	log := logutil.FromContext(ctx)
	findings := make([]finding, len(claims))
	contrasts := make([]bool, len(claims))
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

	var pending []int
	var names []string
	for i, check := range checks {
		v := verdicts[i]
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
		case v.Backed:
			findings[i] = findBacked
		case inside:
			findings[i] = findInside
		case !v.Known || err != nil && len(v.Named) > 0:
			findings[i] = findUnread
		case around:
			findings[i] = findAround
		default:
			if elsewhere || len(v.Mentioned) > 0 && checks[i].own {
				findings[i] = findElsewhere
			}
			if findings[i] == findElsewhere || v.Contrast || len(v.Instead) > 0 {
				pending = append(pending, i)
				names = append(names, v.Mentioned...)
				names = append(names, v.Instead...)
			}
		}
	}
	if len(pending) == 0 {
		return findings, contrasts
	}
	mentioned, err := a.placesMentioned(ctx, names)
	if err != nil {
		log.Warn("atlas mentioned places incomplete: keeping the pairs that mention any", "err", err)
	}
	for _, i := range pending {
		v, spot := verdicts[i], checks[i].spot
		keep := err != nil && len(v.Mentioned) > 0
		for _, name := range slices.Concat(v.Named, v.Mentioned, v.Instead) {
			keep = keep || namedFor(name, claims[i].Label)
			for _, place := range mentioned[fold.Name(name)] {
				keep = keep || place.item == spot || slices.Contains(place.within, spot) ||
					slices.Contains(spotWithin[spot], place.item)
			}
		}
		if keep {
			findings[i] = findMentioned
			continue
		}
		contrasts[i] = v.Contrast || slices.ContainsFunc(v.Instead, func(name string) bool {
			return len(mentioned[fold.Name(name)]) > 0
		})
	}
	return findings, contrasts
}

// hubWord marks a place, folded, that serves a city it is named for, though
// it may stand in a neighboring town.
var hubWord = regexp.MustCompile(`\b(airport|airfield|port|harbor|harbour|station|terminal)\b`)

// namedFor reports whether a name is an airport, port, or station named for
// the place labeled label, as "Marseille Provence Airport" is for Marseille.
func namedFor(name, label string) bool {
	name, label = fold.Name(name), fold.Name(label)
	return label != "" && strings.HasPrefix(name, label+" ") && hubWord.MatchString(name[len(label):])
}

// placesMentioned looks up, keyed by the name in fold.Name form, every place
// with coordinates that a name or English article title can mean, by its
// label, its aliases, or its article, with the places it lies within. A
// failed batch leaves its names out and the lookup goes on, and the failures
// come back joined.
func (a *Atlas) placesMentioned(ctx context.Context, names []string) (map[string][]namedPlace, error) {
	unique := map[string]bool{}
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			unique[n] = true
		}
	}
	all := make([]string, 0, len(unique))
	for n := range unique {
		all = append(all, n)
	}
	slices.Sort(all)

	byName := map[string]map[string]namedPlace{}
	var errs []error
	for start := 0; start < len(all); start += namedBatch {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		batch := all[start:min(len(all), start+namedBatch)]
		var b strings.Builder
		for _, n := range batch {
			b.WriteString(` "`)
			b.WriteString(strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(n))
			b.WriteString(`"@en`)
		}
		query := `SELECT ?name ?item ?anc WHERE {
  VALUES ?name {` + b.String() + ` }
  { ?item rdfs:label|skos:altLabel ?name . }
  UNION { ?article schema:name ?name ; schema:isPartOf <https://en.wikipedia.org/> ; schema:about ?item . }
  FILTER EXISTS { ?item wdt:P625 [] . }
  { ?item wdt:P131* ?anc . } UNION { ?item wdt:P17 ?anc . }
}`
		rows, err := a.lookupRows(ctx, query)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, row := range rows {
			key, item := fold.Name(row["name"]), itemID(row["item"])
			if byName[key] == nil {
				byName[key] = map[string]namedPlace{}
			}
			place := byName[key][item]
			place.item = item
			if anc := itemID(row["anc"]); !slices.Contains(place.within, anc) {
				place.within = append(place.within, anc)
			}
			byName[key][item] = place
		}
	}
	places := make(map[string][]namedPlace, len(byName))
	for key, items := range byName {
		for _, place := range items {
			places[key] = append(places[key], place)
		}
	}
	return places, errors.Join(errs...)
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
		rows, err := a.lookupRows(ctx, query)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, row := range rows {
			title := row["title"]
			place := places[title]
			place.item = itemID(row["item"])
			if anc := itemID(row["anc"]); !slices.Contains(place.within, anc) {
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
