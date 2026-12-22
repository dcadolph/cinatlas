package wikipedia

import (
	"regexp"
	"sort"
	"strings"
)

// An article can drop a recorded place only by saying outright that the
// title was not shot there: another place stood in for it, the title was not
// filmed there, or the story is set there and the title was filmed somewhere
// else. Silence about a place never drops it. A sentence that limits itself
// to part of the shoot says nothing about the whole title, so it states no
// contrast.
var (
	// nameGap is the run of small words that may sit between a lead and the
	// place it speaks of, as in "stood in for the streets of Paris" or "stood
	// in for both London and Paris".
	nameGap = `(?:\s+(?:the|a|an|both|old|historic|period|actual|real|city|town|village|streets?|of|and|` +
		`\d{4}s|\p{Lu}[\p{L}\p{M}'’.-]*,?)){0,4}\s+$`

	// standInLead, just before a place, says another place played it.
	standInLead = regexp.MustCompile(`(?:(?i:\b(?:stood|stands?|standing) in for|\bdoubl(?:ed|es|ing) (?:as|for)|` +
		`\bsubstitut(?:ed|es|ing) for|\bin place of|\bstand-ins? for|` +
		`\bused (?:as|to (?:represent|depict|portray))))` + nameGap)

	// playedAfter, just after a place, says it was recreated or played
	// somewhere else.
	playedAfter = regexp.MustCompile(`^(?:['’]s)?(?:\s+(?i:setting|scenes|streets))?\s+(?i:was|were)\s+` +
		`(?:[\p{L}]+ly\s+)?(?i:recreated|reconstructed|replicated|simulated|played|portrayed|represented|` +
		`depicted|doubled)\s+(?i:in|at|on|by)\b`)

	// deniedLead, just before a place, says the title was not filmed there.
	deniedLead = regexp.MustCompile(`(?:(?i:\b(?:not|never))|(?i:n't))((?:\s+[\p{L}'’-]+){0,3}?)\s+` +
		`(?i:filmed|shot|film|shoot|photographed)(?:\s+(?i:on location))?\s+(?i:in|at|on)` + nameGap)

	// onlyNot opens the words after a denial that undo it, as in "not only
	// filmed in" or "not until later filmed in".
	onlyNot = regexp.MustCompile(`(?i)^\s+(?:only|just|until)\b`)

	// insteadLead, just before a place, puts the shoot somewhere other than
	// the place, counted only in a sentence about the shoot.
	insteadLead = regexp.MustCompile(`(?i:\brather than|\binstead of)(?:\s+(?i:in|at|on))?` + nameGap)

	// setLead, just before a place, makes it where the story happens.
	setLead = regexp.MustCompile(`(?:(\b[\p{L}]+)\s+)?(?i:\b(set|takes place|taking place))\s+(?i:in|on|at)` +
		nameGap)

	// setNoun, just before "set" or "takes place", makes the word a
	// noun or the shoot rather than the story.
	setNoun = regexp.MustCompile(`(?i)^(?:a|the|built|its|sound|film|studio|elaborate|constructed|filming|` +
		`shooting|production|photography)$`)

	// filmedAtName, after a filming phrase, names where it happened.
	filmedAtName = regexp.MustCompile(`\b(?:in|at|on)\s+(` + mentionName.String() + `)`)

	// partial limits a sentence to part of the shoot.
	partial = regexp.MustCompile(`(?i)\b(some|several|certain|a few|a number of|parts? of|partly|partially|` +
		`portions? of|interiors?|exteriors?|pilot|seasons?|episodes?|mostly|primarily|mainly|largely|` +
		`majority|much of|most of|second unit|additional)\b`)
)

// Contrast is what an article states against a claimed place.
type Contrast struct {
	// Stated reports a sentence that says another place stood in for the
	// place, or that the title was not filmed there.
	Stated bool `json:"s,omitempty"`
	// Instead lists the names a sentence says the title was filmed at, beside
	// a sentence that sets the story at the place. Each states a contrast
	// only if it is a place apart from the claimed one, which the caller
	// decides.
	Instead []string `json:"i,omitempty"`
}

// says reports whether the contrast says anything.
func (c Contrast) says() bool {
	return c.Stated || len(c.Instead) > 0
}

// contrastFor returns what English plain text states against a place known
// by names. A sentence that limits itself to part of the shoot states
// nothing.
func contrastFor(text string, names []string) Contrast {
	starts := sentenceStarts(text)
	bounds := func(s int) (int, int) {
		end := len(text)
		if s+1 < len(starts) {
			end = starts[s+1]
		}
		return starts[s], end
	}
	var out Contrast
	seen := map[string]bool{}
	for _, name := range names {
		for from := 0; ; {
			at := strings.Index(text[from:], name)
			if at < 0 {
				break
			}
			at += from
			end := at + len(name)
			from = end
			if !wordEdges(text, at, end) {
				continue
			}
			s := sentenceIndex(starts, at)
			start, stop := bounds(s)
			sentence := text[start:stop]
			if partial.MatchString(sentence) {
				continue
			}
			before, after := text[start:at], text[end:stop]
			if stoodIn(before, after, sentence) || denied(before, sentence) {
				out.Stated = true
				continue
			}
			if !setBefore(before) {
				continue
			}
			for _, near := range []int{s - 1, s, s + 1} {
				if near < 0 || near >= len(starts) {
					continue
				}
				nearStart, nearStop := bounds(near)
				line := text[nearStart:nearStop]
				if near != s && partial.MatchString(line) {
					continue
				}
				for _, other := range filmedElsewhere(line, names) {
					if !seen[other] {
						seen[other] = true
						out.Instead = append(out.Instead, other)
					}
				}
			}
		}
	}
	return out
}

// sentenceIndex returns which of the sentences beginning at starts holds
// text position at.
func sentenceIndex(starts []int, at int) int {
	return sort.SearchInts(starts, at+1) - 1
}

// stoodIn reports whether the words around a place say another place played
// it: a stand-in lead just before it, or a recreation just after it in a
// sentence about the shoot.
func stoodIn(before, after, sentence string) bool {
	return standInLead.MatchString(before) || playedAfter.MatchString(after) && shootWord.MatchString(sentence)
}

// denied reports whether the words just before a place say the title was
// not filmed there, or was filmed somewhere rather than there.
func denied(before, sentence string) bool {
	if m := deniedLead.FindStringSubmatch(before); m != nil && !onlyNot.MatchString(m[1]) {
		return true
	}
	return insteadLead.MatchString(before) && filmingPhrase.MatchString(sentence)
}

// setBefore reports whether the words just before a place make it where the
// story happens, not a set built for the shoot.
func setBefore(before string) bool {
	m := setLead.FindStringSubmatch(before)
	return m != nil && !setNoun.MatchString(m[1])
}

// filmedElsewhere returns the names a sentence puts the shoot at, through a
// filming phrase not undone just before itself, that are none of the
// claimed place's names. Words that are never places are left out.
func filmedElsewhere(line string, names []string) []string {
	var out []string
	for _, p := range filmingPhrase.FindAllStringIndex(line, -1) {
		lead := line[max(0, p[0]-lookBack):p[0]]
		if notFilmed.MatchString(lead) ||
			strings.EqualFold(line[p[0]:p[1]], "shot") && shotNoun.MatchString(lead) {
			continue
		}
		rest := line[p[1]:]
		for _, m := range filmedAtName.FindAllStringSubmatchIndex(rest, -1) {
			if notThere.MatchString(rest[:m[0]]) {
				break
			}
			name := strings.TrimSuffix(strings.TrimSuffix(rest[m[2]:m[3]], "'s"), "’s")
			name = strings.TrimPrefix(name, "The ")
			if name == "" || mentionSkip[name] || sameName(name, names) {
				continue
			}
			out = append(out, name)
			break
		}
	}
	return out
}

// sameName reports whether name is one of names, or part of one, or holds
// one, so that "New York" is not elsewhere from "New York City".
func sameName(name string, names []string) bool {
	for _, n := range names {
		if strings.Contains(n, name) || strings.Contains(name, n) {
			return true
		}
	}
	return false
}

// claimNames returns the names a claim's place goes by in prose: its label
// and article title, each also by the part before a qualifier such as
// "Durham, North Carolina", and its aliases whole. An alias with a
// disambiguator is never written that way in prose and is left out.
func claimNames(c Claim, aliases []string) []string {
	var out []string
	add := func(name string) {
		if name = strings.TrimSpace(name); name != "" && !strings.Contains(name, "(") {
			for _, have := range out {
				if have == name {
					return
				}
			}
			out = append(out, name)
		}
	}
	for _, place := range []string{c.Label, c.Place} {
		full, _, _ := strings.Cut(place, " (")
		add(full)
		if short, _, ok := strings.Cut(full, ","); ok {
			add(short)
		}
	}
	for _, alias := range aliases {
		add(alias)
	}
	return out
}
