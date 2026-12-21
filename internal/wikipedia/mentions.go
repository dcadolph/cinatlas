package wikipedia

import (
	"regexp"
	"sort"
	"strings"
)

// A sentence about the shoot often names a place without linking it, as in
// "Filming took place near Zurich and Chur." Such a name is only read to keep
// a recorded place, never to drop one, so it is read more loosely than a
// link: a place near the shoot still counts.
var (
	// mentionName matches a run of capitalized words, the shape of a place
	// name, such as "Chur" or "Marseille Airport".
	mentionName = regexp.MustCompile(`\p{Lu}[\p{L}\p{M}\x{02BB}\x{02BC}'’-]*` +
		`(?:[ ](?:(?:de|del|da|do|di|du|la|le|les|of|on|upon|am|im|an|der|den|y|e|sur|en)[ ])?` +
		`\p{Lu}[\p{L}\p{M}\x{02BB}\x{02BC}'’-]*)*`)

	// standIn, between the filming phrase and the name, makes the place a
	// stand-in, the story's setting, a plan, or someone's home rather than
	// where shooting happened.
	standIn = regexp.MustCompile(`(?i)\b(represent\w*|stood|stand\w*|double\w*|for|instead|` +
		`replica\w*|recreat\w*|rebuilt|written|planned|set (in|on)|like|resembl\w*|modeled|` +
		`modelled|depict\w*|portray\w*|released|premiere\w*|festival|whereas|although|but|who|` +
		`whose|not|lived|grew up|born|may have|might have|possibly|perhaps|reportedly|allegedly)\b`)
)

// maxMentions caps the names read from one article.
const maxMentions = 80

// mentionSkip holds capitalized words that are never places.
var mentionSkip = map[string]bool{
	"January": true, "February": true, "March": true, "April": true, "May": true, "June": true,
	"July": true, "August": true, "September": true, "October": true, "November": true,
	"December": true, "Monday": true, "Tuesday": true, "Wednesday": true, "Thursday": true,
	"Friday": true, "Saturday": true, "Sunday": true, "The": true, "A": true, "An": true,
	"In": true, "On": true, "At": true,
}

// mentions returns the names a sentence about the shoot puts it at, read
// loosely, sorted, from plain text whose links are links: unlinked names, and
// the title and shown text of each link the strict reading of links passes
// over, such as a hub at the end of a long list.
func mentions(text string, links []sectionLink) []string {
	seen := map[string]bool{}
	var out []string
	for _, l := range links {
		if len(out) >= maxMentions-1 {
			break
		}
		if !mentionedAt(text, l.start) || filmedAt(text, l.start) && !undoneAfter(text[l.end:]) {
			continue
		}
		for _, name := range []string{l.title, text[l.start:l.end]} {
			if !seen[name] {
				seen[name] = true
				out = append(out, name)
			}
		}
	}
	for _, m := range mentionName.FindAllStringIndex(text, -1) {
		if len(out) == maxMentions {
			break
		}
		if inLink(links, m[0]) || !mentionedAt(text, m[0]) {
			continue
		}
		name := strings.TrimSuffix(strings.TrimSuffix(text[m[0]:m[1]], "'s"), "’s")
		name = strings.TrimPrefix(name, "The ")
		if name == "" || mentionSkip[name] || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// inLink reports whether text position at falls inside a link's text.
func inLink(links []sectionLink, at int) bool {
	for _, l := range links {
		if at >= l.start && at < l.end {
			return true
		}
	}
	return false
}

// abbreviation matches, at the end of text before a period, a short form
// whose period does not end the sentence, such as "St" in "St. Luke's".
var abbreviation = regexp.MustCompile(`(?:^|[^\p{L}])(?:St|Ste|Mt|Ft|Dr|Mr|Mrs|Ms|Jr|Sr|Ave|Blvd|Rd|No|Co|Inc|Ltd|` +
	`U\.S|U\.K|D\.C|\p{Lu})$`)

// abbreviated reports whether the period after text closes a short form
// rather than a sentence.
func abbreviated(text string) bool {
	return abbreviation.MatchString(text)
}

// mentionedAt reports whether the sentence holding text[at:] names a place
// shooting happened at: a filming phrase comes before it, not undone just
// before itself, and nothing between them makes the place a stand-in.
func mentionedAt(text string, at int) bool {
	start := 0
	for _, m := range sentenceEnd.FindAllStringIndex(text[:at], -1) {
		if !abbreviated(text[:m[0]]) {
			start = m[1]
		}
	}
	before := text[start:at]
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
	return !standIn.MatchString(before[p[1]:])
}
