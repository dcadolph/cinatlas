package wikipedia

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A title page may say one place played another only when the title's own
// article says so. The proof names both places, in one sentence or in two
// neighboring ones: the filming place stood in for the story's place, the
// story's place was recreated at the filming place, scenes set in one were
// filmed in the other, or the title is set in one and was filmed in the
// other. A sentence about part of the shoot is proof here, unlike in
// contrastFor, since a stand-in need not last the whole title.
var (
	// sceneGap is what may sit between "set in" and a place: a few plain
	// words, then capitalized ones, as in "set at a publishing house in London".
	sceneGap = `(?:\s+[\p{Ll}\d][\p{L}\p{M}\d'’-]*){0,5}(?:\s+\p{Lu}[\p{L}\p{M}'’.-]*,?(?:\s+(?:and|the|of))*){0,4}\s+$`

	// playedLead matches the words that make what follows the place played.
	playedLead = regexp.MustCompile(`(?i)\b(?:(?:stood|stands?|standing) in for|` +
		`doubl(?:ed|es|ing|e) (?:as|for)|substitut(?:ed?|es|ing) for|pass(?:ed|es|ing)? for|` +
		`pos(?:ed|es|ing) as|stand-?ins? for|(?:made|dressed) (?:up )?to look like|` +
		`masquerad(?:ed|es|ing) as|fill(?:ed|s|ing)? in for|in place of|` +
		`used (?:as|for|to (?:represent|depict|portray|recreate|simulate)))`)

	// playedGap is what may sit between playedLead and the place played: a
	// few plain words, then other places of the same list.
	playedGap = regexp.MustCompile(`^(?:\s+(?:[\p{Ll}\d][\p{L}\p{M}\d'’-]*|"|“)){0,7}` +
		`(?:\s+\p{Lu}[\p{L}\p{M}'’.-]*,?(?:\s+(?:and|the|of|&))*){0,6}\s+$`)

	// gapBreak, inside that gap, starts another thought.
	gapBreak = regexp.MustCompile(`(?i)\b(while|where|which|who|whose|with|but|when|after|before|because|during|` +
		`filming|filmed|shot|shooting|shoot|stunts?|actors?|actress\w*)\b`)

	// plainUse, inside the gap after "used as" or "used for", names a use
	// that is not playing a place, as in "used as a location in Toronto".
	plainUse = regexp.MustCompile(`(?i)\b(locations?|base|bases|studios?|sets?|production|backlot|inspiration|` +
		`reference|model|backdrop)\b`)

	// ownClause, just after a place that ends a list, makes the place open a
	// clause of its own, as in "stood in for Shanghai, and London's tower was
	// used as the lobby".
	ownClause = regexp.MustCompile(`^[^,;.]*\b(?:was|were|is|are|has|had|served|serves|doubled|doubles|stood|stands|` +
		`became|provided|played|acted|appears?|appeared)\b`)

	// setScenes lets "set" and "scenes" through when they place the story,
	// as in "doubled for scenes set in Paris" or "the setting of Paris".
	setScenes = regexp.MustCompile(`(?i)\b(?:scenes?\s+)?set\s+(?:in|at|on)\b`)

	// unsure, in the words before a stand-in phrase, makes it a plan, a
	// rejected idea, or a denial.
	unsure = regexp.MustCompile(`(?i)(?:\b(not|never|planned|plans|considered|intended|originally|initially|` +
		`would have|could have|might|scouted|rejected|hoped|instead of|rather than|too|unable|refused|` +
		`previously|earlier film)\b|n't\b)`)

	// newSubject starts a clause of its own between a place and the stand-in
	// phrase, whose subject may be somewhere else.
	newSubject = regexp.MustCompile(`(?:[,;:–—]|\b(?:with|while|whereas|and|but|as|then|before|after)\b)` +
		`[^,;:]*?\p{Lu}`)

	// sameList matches the rest of a list the place is in, up to the
	// stand-in phrase.
	sameList = regexp.MustCompile(`^(?:['’]s?)?(?:\s*(?:,|&|\band\b|\bthe\b|\bof\b|\bin\b|\bboth\b|\ball\b|\beach\b|` +
		`\(|\)|\p{Lu}[\p{L}\p{M}'’.-]*))*\s*(?:,?\s*(?:which|that))?(?:\s+(?:also|has|have|was|were|is|are|would|` +
		`will|often|frequently|both|all|a|as|then|to|the|able))*\s*$`)

	// listAnd ties places in a list, which a trailing "which" speaks for only
	// from its last one.
	listAnd = regexp.MustCompile(`(?:\band\b|&)`)

	// whichTail ends the words before a stand-in phrase with a relative.
	whichTail = regexp.MustCompile(`\b(?:which|that)(?:\s+[\p{Ll}]+){0,3}\s*$`)

	// whereName opens a clause about a spot inside the place, as in
	// "Toronto, where Casa Loma doubled for".
	whereName = regexp.MustCompile(`^,?\s+where\s+[^,;]*$`)

	// plainSubject is a stand-in sentence's subject when it points back to
	// the place in the sentence before.
	plainSubject = regexp.MustCompile(`^\s*(?:The (?:city|town|village|location|area|region|island|state|country|` +
		`province|site|area's|city's|town's)|It|This|There|Here)\b[^\p{Lu}]*$`)

	// besidePlace, just before a filming place, puts the shoot around it.
	besidePlace = regexp.MustCompile(`(?i)\b(?:near|outside|from|beyond|like|(?:north|south|east|west)\w* of)\s+(?:the\s+)?$`)

	// longerName, just before a place's name, makes it part of another name,
	// such as "Mexico" in "New Mexico".
	longerName = regexp.MustCompile(`\b(?:New|North|South|East|West|Northern|Southern|Eastern|Western)\s+$`)

	// eventAfter, just after a place's name, makes it a festival or a
	// company rather than the place.
	eventAfter = regexp.MustCompile(`^(?:\s+\p{Lu}[\p{L}]*){0,2}\s+(?:Festival|Awards?|Times|Post|Tribune|Herald|` +
		`Pictures|Entertainment|Productions?|Films|Symphony|Orchestra)\b`)

	// sceneSet, just before a place, sets some scenes there.
	sceneSet = regexp.MustCompile(`(?i:\b(?:scenes?|sequences?|exteriors?|interiors?|parts?|portions?|segments?|` +
		`sections?|episodes?)\b)[^.;]{0,60}\b(?i:set|taking place|that take place|supposed to be|depicting|` +
		`representing)(?:\s+(?i:in|on|at))?` + sceneGap)

	// forScenes, between a filming place and a place where scenes are set,
	// ties the two, as in "moved to Hawaii for the scenes set in Peru".
	forScenes = regexp.MustCompile(`^[^.;,]{0,60}\bfor\b[^.;,]{0,60}\b(?i:scenes?|sequences?|exteriors?|interiors?)\s+` +
		`(?i:set)\s+(?i:in|on|at)` + sceneGap)

	// otherWork, in a sentence that sets a story, may make it the story of
	// another work.
	otherWork = regexp.MustCompile(`(?i)\b(novel|book|play|musical|original|sequel|prequel|remake|version|unlike|` +
		`comics?|manga|short story|memoir)\b`)

	// eachOwn pairs places one to one in an order the reader cannot follow.
	eachOwn = regexp.MustCompile(`(?i)\brespectively\b`)
)

// minNameLetters is the shortest name read in prose. Shorter ones, such as
// "MA", are codes that match other words.
const minNameLetters = 3

// StandInPair is a filming place and a story place of one title, each by the
// names prose may use for it.
type StandInPair struct {
	// Shot names the filming place.
	Shot []string
	// Story names the place the story is set.
	Story []string
	// Rivals names the title's other filming places that neither hold the
	// filming place nor sit inside it.
	Rivals []string
	// StoryShot reports that the title was also filmed at the story place, so
	// being set there and filmed elsewhere proves nothing.
	StoryShot bool
}

// Article is a title's English article, read once for many pairs. It is safe
// for concurrent use.
type Article struct {
	// text is the plain text without the sections that retell the story.
	text string
	// starts is where each sentence of text begins.
	starts []int
	// plot is the plain text of the sections that retell the story.
	plot string
}

// ReadArticle reads an article's wikitext.
func ReadArticle(wikitext string) *Article {
	text := backingText(wikitext)
	plot, _ := plainText(storyOnly(wikitext))
	return &Article{text: text, starts: sentenceStarts(text), plot: plot}
}

// storyOnly returns the sections of the article that retell the story, the
// cast left out, since a cast list names places in characters' titles.
func storyOnly(wikitext string) string {
	var b strings.Builder
	keep, last := false, 0
	for _, m := range headingLine.FindAllStringSubmatchIndex(wikitext, -1) {
		if keep {
			b.WriteString(wikitext[last:m[0]])
		}
		heading := wikitext[m[2]:m[3]]
		keep = storySection.MatchString(heading) && !strings.EqualFold(heading, "cast")
		last = m[1]
	}
	if keep {
		b.WriteString(wikitext[last:])
	}
	return b.String()
}

// PlotNames reports whether the article's plot names a place by any of names.
func (a *Article) PlotNames(names ...string) bool {
	return NamesPlace(a.plot, names...)
}

// NamesPlace reports whether text names a place by any of names.
func NamesPlace(text string, names ...string) bool {
	return len(placeSpans(text, names)) > 0
}

// StandIn returns the words of the article that prove the filming place
// played the story's place, and whether there are any.
func (a *Article) StandIn(p StandInPair) (string, bool) {
	for _, x := range placeSpans(a.text, p.Story) {
		s := sentenceIndex(a.starts, x.start)
		start, stop := a.bounds(s)
		sentence := a.text[start:stop]
		if eachOwn.MatchString(sentence) {
			continue
		}
		at := span{x.start - start, x.end - start}
		if playedBy(sentence, at, p) || recreatedAt(sentence, at, p) || scenesFilmed(sentence, at, p) {
			return tidy(sentence), true
		}
		if s > 0 {
			prevStart, _ := a.bounds(s - 1)
			if pointsBack(a.text[prevStart:start], sentence, at, p) {
				return tidy(a.text[prevStart:stop]), true
			}
		}
		if from, to, ok := a.setAndFilmed(s, at, p); ok {
			return tidy(a.text[from:to]), true
		}
	}
	return "", false
}

// bounds returns where sentence s begins and ends.
func (a *Article) bounds(s int) (int, int) {
	if s+1 < len(a.starts) {
		return a.starts[s], a.starts[s+1]
	}
	return a.starts[s], len(a.text)
}

// span is where a place's name sits in some text.
type span struct {
	// start is where the name begins.
	start int
	// end is where the name ends.
	end int
}

// placeSpans returns where text names a place, in order. A code, a name in
// lower case, and a name that is part of another place's or an event's name
// are passed over.
func placeSpans(text string, names []string) []span {
	var out []span
	for _, name := range names {
		first, _ := utf8.DecodeRuneInString(name)
		if utf8.RuneCountInString(name) < minNameLetters || !unicode.IsUpper(first) {
			continue
		}
		for from := 0; ; {
			at := strings.Index(text[from:], name)
			if at < 0 {
				break
			}
			at += from
			from = at + len(name)
			if wordEdges(text, at, from) && !longerName.MatchString(text[max(0, at-abbreviationTail):at]) &&
				!eventAfter.MatchString(text[from:]) {
				out = append(out, span{at, from})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].start < out[j].start })
	return out
}

// playedLeadBefore returns where the stand-in phrase that speaks of the place
// at x begins.
func playedLeadBefore(sentence string, x span) (int, bool) {
	leads := playedLead.FindAllStringIndex(sentence[:x.start], -1)
	if len(leads) == 0 {
		return 0, false
	}
	lead := leads[len(leads)-1]
	gap := sentence[lead[1]:x.start]
	words := setScenes.ReplaceAllString(gap, "")
	used := strings.HasPrefix(strings.ToLower(sentence[lead[0]:lead[1]]), "used")
	if !playedGap.MatchString(gap) || gapBreak.MatchString(words) || used && plainUse.MatchString(words) ||
		unsure.MatchString(sentence[max(0, lead[0]-lookBack):lead[0]]) {
		return 0, false
	}
	if listAnd.MatchString(gap) && ownClause.MatchString(sentence[x.end:]) {
		return 0, false
	}
	return lead[0], true
}

// playedBy reports whether the sentence says the filming place stood in for
// the story's place at x.
func playedBy(sentence string, x span, p StandInPair) bool {
	lead, ok := playedLeadBefore(sentence, x)
	if !ok {
		return false
	}
	before := sentence[:lead]
	shots := placeSpans(before, p.Shot)
	if len(shots) == 0 {
		return false
	}
	y := shots[len(shots)-1]
	return !besidePlace.MatchString(before[:y.start]) && speaksFor(before[y.end:], p.Rivals)
}

// speaksFor reports whether the words between a filming place and a stand-in
// phrase keep the place as the one standing in.
func speaksFor(between string, rivals []string) bool {
	if sameList.MatchString(between) {
		return !whichTail.MatchString(between) || !listAnd.MatchString(between)
	}
	if len(placeSpans(between, rivals)) > 0 {
		return false
	}
	return whereName.MatchString(between) || !newSubject.MatchString(between)
}

// recreatedAt reports whether the sentence says the story's place at x was
// recreated at the filming place.
func recreatedAt(sentence string, x span, p StandInPair) bool {
	after := sentence[x.end:]
	m := playedAfter.FindStringIndex(after)
	if m == nil || unsure.MatchString(after[:m[1]]) {
		return false
	}
	rest := after[m[1]:]
	shots := placeSpans(rest, p.Shot)
	return len(shots) > 0 && !besidePlace.MatchString(rest[:shots[0].start]) &&
		!strings.ContainsAny(rest[:shots[0].start], ";") && len(placeSpans(rest[:shots[0].start], p.Rivals)) == 0
}

// scenesFilmed reports whether the sentence says scenes set at the story's
// place, at x, were filmed at the filming place.
func scenesFilmed(sentence string, x span, p StandInPair) bool {
	for _, y := range placeSpans(sentence[:x.start], p.Shot) {
		if filmedAt(sentence, y.start) && forScenes.MatchString(sentence[y.end:x.start]) {
			return true
		}
	}
	if !sceneSet.MatchString(sentence[:x.start]) {
		return false
	}
	for _, y := range placeSpans(sentence[x.end:], p.Shot) {
		between := sentence[x.end : x.end+y.start]
		if filmedAt(sentence, x.end+y.start) && filmingPhrase.MatchString(between) &&
			!setLead.MatchString(between+" ") && !strings.Contains(between, ";") &&
			!setScenes.MatchString(between) {
			return true
		}
	}
	return false
}

// pointsBack reports whether the sentence says a place it only points back to
// stood in for the story's place at x, and the sentence before puts the shoot
// at the filming place and at no other.
func pointsBack(prev, sentence string, x span, p StandInPair) bool {
	lead, ok := playedLeadBefore(sentence, x)
	if !ok || !plainSubject.MatchString(sentence[:lead]) || len(placeSpans(prev, p.Rivals)) > 0 {
		return false
	}
	for _, y := range placeSpans(prev, p.Shot) {
		if filmedAt(prev, y.start) {
			return true
		}
	}
	return false
}

// setAndFilmed returns the sentences, from s and its neighbors, that set the
// title at the story's place, at x in s, and film it at the filming place.
// They prove nothing when the title was filmed at the story's place too, or
// when only some scenes are set there, since a neighboring sentence may speak
// of others.
func (a *Article) setAndFilmed(s int, x span, p StandInPair) (int, int, bool) {
	start, stop := a.bounds(s)
	sentence := a.text[start:stop]
	if p.StoryShot || !setBefore(sentence[:x.start]) || partial.MatchString(sentence) ||
		sceneSet.MatchString(sentence[:x.start]) || otherWork.MatchString(sentence) || a.filmedIn(p.Story) {
		return 0, 0, false
	}
	for _, near := range []int{s, s + 1, s - 1} {
		if near < 0 || near >= len(a.starts) {
			continue
		}
		from, to := a.bounds(near)
		line := a.text[from:to]
		if partial.MatchString(line) {
			continue
		}
		for _, y := range placeSpans(line, p.Shot) {
			if filmedAt(line, y.start) && !undoneAfter(line[y.end:]) {
				return min(from, start), max(to, stop), true
			}
		}
	}
	return 0, 0, false
}

// filmedIn reports whether any sentence of the article puts the shoot at a
// place.
func (a *Article) filmedIn(names []string) bool {
	for _, at := range placeSpans(a.text, names) {
		if filmedAt(a.text, at.start) {
			return true
		}
	}
	return false
}

// tidy joins a passage's lines and runs of spaces into single spaces.
func tidy(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// ProseNames returns the names prose may use for a place, from its label, its
// article's title, and its aliases.
func ProseNames(label, article string, aliases ...string) []string {
	return claimNames(Claim{Label: label, Place: article}, aliases)
}
