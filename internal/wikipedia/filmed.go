package wikipedia

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/dcadolph/cinatlas/internal/model"
)

// A filming section links many pages that are not where the film was shot:
// the story's setting, a town used as a distance marker, a place another
// place stood in for, a festival, a company. A link is kept only when its own
// sentence puts the shoot there, which means a filming phrase comes before the
// link and nothing between them turns the place into something else.
var (
	// filmingPhrase marks a sentence that says where shooting happened.
	filmingPhrase = regexp.MustCompile(`(?i)\b(filmed|shot|filming (took place|began|` +
		`continued|occurred|moved|was done|locations? (included|include|were|was))|` +
		`shooting (began|took place|continued|moved|occurred|locations? (included|were|was))|` +
		`photography (began|took place|occurred|continued|moved|commenced)|` +
		`location (shooting|filming|work)|on location|` +
		`production (moved|took place|relocated)|sets? (was|were) built)\b`)

	// notFilmed, just before a filming phrase, says the shoot did not happen
	// as written: it was denied, only planned, or happened elsewhere.
	notFilmed = regexp.MustCompile(`(?i)\b(no|not|never|n't|planned|intended|be|would have|` +
		`hoped|considered|scouted|scouting|rejected|instead|contested|disputed|some sources|` +
		`may have|might have|possibly|perhaps|reportedly|allegedly|test)\b`)

	// shotNoun, just before "shot", makes it a noun, a single camera shot,
	// whose subject may be seen from far away.
	shotNoun = regexp.MustCompile(`(?i)\b(the|a|an|this|that|panning|establishing|aerial|` +
		`opening|closing|final|first|last|wide|long)\W*$`)

	// notThere, between the filming phrase and the link, makes the place a
	// landmark, a stand-in, a plan, or a mention rather than where shooting
	// happened.
	notThere = regexp.MustCompile(`(?i)\b(near|nearby|from|outside|represent\w*|stood|stand\w*|` +
		`double\w*|for|instead|replica\w*|recreat\w*|rebuilt|written|planned|set (in|on)|like|` +
		`resembl\w*|modeled|modelled|depict\w*|portray\w*|hours?|miles?|kilomet\w*|km|` +
		`released|premiere\w*|festival|while|whereas|although|but|who|whose|not|after|before|` +
		`(north|south|east|west|northeast|northwest|southeast|southwest)(ern|ward)?\W+of|down|test|seen|visible|background|` +
		`next to|close to|adjacent|beside|between|lived|grew up|` +
		`may have|might have|possibly|perhaps|reportedly|allegedly)\b`)

	// notHere, just after the link, makes the place a birthplace or a marker
	// for an area around it.
	notHere = regexp.MustCompile(`(?i)^\W*(born|native|area|region|vicinity)\b`)

	// cutLater, later in the link's sentence, says the footage shot there
	// did not make it into the film.
	cutLater = regexp.MustCompile(`(?i)\b(was|were) (later )?(cut|deleted|removed)\b|\bcut from\b`)

	// refPattern matches inline citations, which carry links of their own.
	refPattern = regexp.MustCompile(`(?s)<ref[^>]*/>|<ref[^>]*>.*?</ref>|<!--.*?-->`)

	// templatePattern matches one innermost template.
	templatePattern = regexp.MustCompile(`\{\{[^{}]*\}\}`)

	// tagPattern matches any remaining HTML tag.
	tagPattern = regexp.MustCompile(`<[^>]+>`)

	// linkPattern matches one innermost wiki link, with or without its own text.
	linkPattern = regexp.MustCompile(`\[\[([^\[\]|]+)(?:\|([^\[\]]*))?\]\]`)

	// sentenceEnd matches the end of a sentence or a line.
	sentenceEnd = regexp.MustCompile(`[.!?]["')]?\s|\n`)
)

const (
	// lookBack is how far before a filming phrase notFilmed is checked.
	lookBack = 40
	// lookAhead is how far after a link notHere is checked.
	lookAhead = 20
)

// nonArticle holds link prefixes that name another namespace or wiki.
var nonArticle = map[string]bool{
	"file": true, "image": true, "category": true, "media": true,
	"wikt": true, "wiktionary": true, "commons": true,
}

// filmedTitles returns the titles, as the API writes them, of the links in a
// section's wikitext that their sentence names as a place shooting happened,
// each with where the text first does.
func filmedTitles(wikitext string) map[string]int {
	text, links := plainText(wikitext)
	out := map[string]int{}
	for _, l := range links {
		if _, seen := out[l.title]; !seen && filmedAt(text, l.start) && !undoneAfter(text[l.end:]) {
			out[l.title] = l.start
		}
	}
	return out
}

// Filming is what the filming section of a title's article says of the shoot.
type Filming struct {
	// Places are the places it links, in the order it names them.
	Places []model.Location
	// text is the section's plain text.
	text string
	// links are the links in text.
	links []sectionLink
}

// NewFilming returns the filming section in wikitext, with places as the ones
// it links. It sets the Article field of each.
func NewFilming(places []model.Location, wikitext string) *Filming {
	f := &Filming{Places: slices.Clone(places)}
	f.text, f.links = plainText(wikitext)
	for i := range f.Places {
		f.Places[i].Article = f.At(f.Places[i].Name)
	}
	return f
}

// At returns where the section first says the title was shot at a place with
// one of names, counted from 1, or 0 when it never does.
func (f *Filming) At(names ...string) int {
	if f == nil {
		return 0
	}
	first := -1
	note := func(at int) {
		if at >= 0 && (first < 0 || at < first) {
			first = at
		}
	}
	for _, name := range names {
		if name == "" {
			continue
		}
		note(f.shotAt(name))
		for _, l := range f.links {
			if l.title == name && filmedAt(f.text, l.start) && !undoneAfter(f.text[l.end:]) {
				note(l.start)
			}
		}
	}
	return first + 1
}

// Speaks reports whether a sentence of the section speaks of the shoot and of a
// place with one of names together, which backs the place without saying the
// title was shot there.
func (f *Filming) Speaks(names ...string) bool {
	return f != nil && slices.ContainsFunc(names, func(name string) bool {
		return name != "" && (filmedNamed(f.text, name) || slices.ContainsFunc(f.links, func(l sectionLink) bool {
			return l.title == name && shootNear(f.text, l.start, l.end)
		}))
	})
}

// shotAt returns where the section's text first says the title was shot at the
// place it names in full as name, less any qualifier, or -1. A sentence that
// only speaks of the shoot and the place does not count.
func (f *Filming) shotAt(name string) int {
	name, _, _ = strings.Cut(name, " (")
	for from := 0; ; {
		at := strings.Index(f.text[from:], name)
		if at < 0 || name == "" {
			return -1
		}
		at += from
		end := at + len(name)
		if wordEdges(f.text, at, end) && filmedAt(f.text, at) && !undoneAfter(f.text[end:]) {
			return at
		}
		from = end
	}
}

// sectionLink is one link in plain text: its title and where its text sits.
type sectionLink struct {
	// title is the link target as the API reports it.
	title string
	// start is where the link's text begins.
	start int
	// end is where the link's text ends.
	end int
}

// plainText strips citations, templates, and tags from wikitext, replaces each
// link with its text, and reports where each article link landed.
func plainText(wikitext string) (string, []sectionLink) {
	text := refPattern.ReplaceAllString(wikitext, "")
	for {
		next := templatePattern.ReplaceAllString(text, "")
		if next == text {
			break
		}
		text = next
	}
	text = tagPattern.ReplaceAllString(text, "")
	text = strings.ReplaceAll(text, "&nbsp;", " ")

	var b strings.Builder
	var links []sectionLink
	last := 0
	for _, m := range linkPattern.FindAllStringSubmatchIndex(text, -1) {
		b.WriteString(text[last:m[0]])
		target := text[m[2]:m[3]]
		shown := target
		if m[4] >= 0 {
			shown = text[m[4]:m[5]]
		}
		if title, ok := articleTitle(target); ok {
			links = append(links, sectionLink{title: title, start: b.Len(), end: b.Len() + len(shown)})
		}
		b.WriteString(shown)
		last = m[1]
	}
	b.WriteString(text[last:])
	return b.String(), links
}

// articleTitle normalizes a link target the way the API reports it: no
// section anchor, spaces for underscores, a capital first letter. It reports
// false for targets outside the article namespace.
func articleTitle(target string) (string, bool) {
	target, _, _ = strings.Cut(target, "#")
	target = strings.TrimSpace(strings.ReplaceAll(target, "_", " "))
	if target == "" || strings.HasPrefix(target, ":") {
		return "", false
	}
	if prefix, _, ok := strings.Cut(target, ":"); ok && nonArticle[strings.ToLower(prefix)] {
		return "", false
	}
	r, n := utf8.DecodeRuneInString(target)
	return string(unicode.ToUpper(r)) + target[n:], true
}

// undoneAfter reports whether the text after a link, to the end of its
// sentence, makes the place a birthplace or an area marker, or says the
// footage was cut.
func undoneAfter(rest string) bool {
	if notHere.MatchString(rest[:min(len(rest), lookAhead)]) {
		return true
	}
	if end := sentenceEnd.FindStringIndex(rest); end != nil {
		rest = rest[:end[0]]
	}
	return cutLater.MatchString(rest)
}

// sentenceStart returns where the sentence holding text[at:] begins: the end
// of the last sentenceEnd match before at. It reads back from at, since a
// search from the top for each link costs a long article the square of its
// length.
func sentenceStart(text string, at int) int {
	for end := at; end > 0; end-- {
		switch text[end-1] {
		case '\n':
			return end
		case ' ', '\t', '\f', '\r':
			mark := end - 2
			if mark > 0 && strings.IndexByte(`"')`, text[mark]) >= 0 {
				mark--
			}
			if mark >= 0 && strings.IndexByte(".!?", text[mark]) >= 0 {
				return end
			}
		}
	}
	return 0
}

// filmedAt reports whether the sentence holding text[at:] puts shooting there:
// the last filming phrase before it is a verb that is not undone just before
// itself, and nothing between the phrase and the place makes the place
// something else.
func filmedAt(text string, at int) bool {
	before := text[sentenceStart(text, at):at]
	phrases := filmingPhrase.FindAllStringIndex(before, -1)
	if len(phrases) == 0 {
		return false
	}
	p := phrases[len(phrases)-1]
	lead := before[max(0, p[0]-lookBack):p[0]]
	if notFilmed.MatchString(lead) {
		return false
	}
	if strings.EqualFold(before[p[0]:p[1]], "shot") && shotNoun.MatchString(lead) {
		return false
	}
	return !notThere.MatchString(before[p[1]:])
}
