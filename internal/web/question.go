package web

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// Question kinds a typed sentence can map to.
const (
	// askPlace asks what was filmed at a place.
	askPlace = "place"
	// askDisguises asks what a place has stood in for.
	askDisguises = "disguises"
	// askStandIns asks which places have stood in for a place.
	askStandIns = "standins"
	// askTitle asks where a film or series was filmed.
	askTitle = "title"
	// askCareer asks where a person's films and series were shot.
	askCareer = "career"
)

// question is a typed sentence read as one of the site's questions.
type question struct {
	// Kind is which question was asked.
	Kind string
	// Subject is the place, title, or person the question is about.
	Subject string
}

// questionPattern pairs a sentence shape with the question it asks. The
// pattern's first group captures the subject.
type questionPattern struct {
	// kind is the question the shape asks.
	kind string
	// re matches the whole normalized sentence.
	re *regexp.Regexp
}

// placeWords are the nouns that make "which cities have played New York" a
// question about places rather than about actors.
const placeWords = `(?:cities|city|places|place|towns|town|countries|country|locations|location|spots)`

// standInVerbs are the phrasings for one place appearing as another.
const standInVerbs = `(?:pretended to be|pretend to be|pretends to be|stood in for|stand in for|stands in for|` +
	`doubled for|doubled as|double for|double as|doubles for|played|play|plays|posed as|faked|fake)`

// questionPatterns lists the sentence shapes search answers directly, most
// specific first. Every pattern matches the whole sentence after
// normalizeQuestion, so a plain title such as "Where Eagles Dare" never
// matches.
var questionPatterns = []questionPattern{
	{askStandIns, regexp.MustCompile(`^(?:which|what) ` + placeWords +
		` (?:have |has |did |do |does )?` + standInVerbs + ` (.+)$`)},
	{askStandIns, regexp.MustCompile(`^(?:who|what|where) (?:has |have )?` +
		`(?:stood in for|doubled for|doubles for|pretended to be) (.+)$`)},
	{askStandIns, regexp.MustCompile(`^(?:body doubles|stand ins|stand-ins|doubles) (?:for|of) (.+)$`)},
	{askDisguises, regexp.MustCompile(`^(?:what|which places|which cities|where) (?:has|have|did|does|do) ` +
		`(.+?) (?:pretended to be|pretend to be|stood in for|stand in for|doubled for|doubled as|double for|` +
		`double as|played on screen|play on screen|posed as)$`)},
	{askDisguises, regexp.MustCompile(`^(.+?) (?:body doubles|disguises)$`)},
	{askPlace, regexp.MustCompile(`^(?:what|which)(?:'s)?(?: films?| movies?| shows?| series| tv shows?| titles?)?` +
		`(?: was| were| is| are| has been| have been| got| gets)? (?:filmed|shot|made) ` +
		`(?:in|at|on|around|near) (.+)$`)},
	{askPlace, regexp.MustCompile(`^(?:films?|movies?|shows?|everything) (?:filmed|shot|made) ` +
		`(?:in|at|on|around|near) (.+)$`)},
	{askCareer, regexp.MustCompile(`^(?:everywhere|every place|all the places|where) (.+?) ` +
		`(?:has|have|had|did|ever) (?:ever )?(?:filmed|shot|worked)$`)},
	{askCareer, regexp.MustCompile(`^(?:everywhere|where) (?:was |were )?(.+?)'s? (?:titles|films|movies|series|shows|work)` +
		`(?: were| was)? (?:filmed|shot)$`)},
	{askCareer, regexp.MustCompile(`^where (?:has|have|did) (.+?) (?:ever )?(?:filmed|film|shot|shoot|worked|work)$`)},
	{askTitle, regexp.MustCompile(`^where (?:was|were|is|are) (.+?) (?:really |actually )?(?:filmed|shot|made)$`)},
	{askTitle, regexp.MustCompile(`^where (?:did they|do they) (?:film|shoot) (.+)$`)},
	{askTitle, regexp.MustCompile(`^(.+?) filming locations?$`)},
}

// leadIns are polite openings dropped before matching.
var leadIns = []string{
	"show me ", "tell me ", "i want to know ", "can you tell me ", "do you know ",
}

// normalizeQuestion lowercases a sentence, drops a polite opening and closing
// punctuation, and folds runs of spaces, so the patterns see one shape.
func normalizeQuestion(raw string) string {
	q := strings.ToLower(strings.Join(strings.Fields(raw), " "))
	q = strings.TrimRight(q, "?!. ")
	for _, lead := range leadIns {
		q = strings.TrimPrefix(q, lead)
	}
	return strings.ReplaceAll(q, "’", "'")
}

// parseQuestion reads a typed sentence as one of the site's questions. The
// subject keeps the reader's own capitals. It reports false for anything that
// is not one of the known shapes, which then searches as typed.
func parseQuestion(raw string) (question, bool) {
	norm := normalizeQuestion(raw)
	if !strings.Contains(norm, " ") {
		return question{}, false
	}
	for _, p := range questionPatterns {
		m := p.re.FindStringSubmatchIndex(norm)
		if m == nil {
			continue
		}
		subject := strings.TrimSpace(norm[m[2]:m[3]])
		if original := originalCase(raw, subject); original != "" {
			subject = original
		}
		subject = strings.TrimSpace(strings.TrimPrefix(subject, "the city of "))
		if subject == "" {
			return question{}, false
		}
		return question{Kind: p.kind, Subject: subject}, true
	}
	return question{}, false
}

// originalCase finds the lowercased subject inside the raw sentence and returns
// it as the reader typed it, or "" when spacing differs too much to find.
func originalCase(raw, lower string) string {
	flat := strings.ReplaceAll(strings.Join(strings.Fields(raw), " "), "’", "'")
	folded := strings.ToLower(flat)
	if len(folded) != len(flat) {
		return ""
	}
	i := strings.Index(folded, lower)
	if i < 0 {
		return ""
	}
	return flat[i : i+len(lower)]
}

// questionPath returns the page that answers a question. A title question
// looks the title up so it lands on the film or series itself, and falls back
// to the search page when nothing matches.
func (s *Server) questionPath(ctx context.Context, q question) string {
	v := url.QueryEscape(q.Subject)
	if q.Kind != askTitle && q.Kind != askCareer {
		v = url.QueryEscape(placeName(q.Subject))
	}
	switch q.Kind {
	case askPlace:
		return "/place?q=" + v
	case askDisguises:
		return "/doubles?q=" + v
	case askStandIns:
		return "/doubles?q=" + v + "&reverse=1"
	case askCareer:
		return "/globe?q=" + v
	default:
		multi, err := s.tmdb.SearchMulti(ctx, q.Subject)
		if err != nil {
			s.log.Error("question title search failed", "title", q.Subject, "err", err)
			return "/search?q=" + v
		}
		switch {
		case multi.First == "tv" && len(multi.Shows) > 0:
			return multi.Shows[0].Path()
		case len(multi.Movies) > 0:
			return multi.Movies[0].Path()
		case len(multi.Shows) > 0:
			return multi.Shows[0].Path()
		}
		return "/search?q=" + v
	}
}

// answerQuestion redirects a sentence search to the page that answers it and
// reports whether it did.
func (s *Server) answerQuestion(w http.ResponseWriter, r *http.Request, raw string) bool {
	q, ok := parseQuestion(raw)
	if !ok {
		return false
	}
	http.Redirect(w, r, s.questionPath(r.Context(), q), http.StatusFound)
	return true
}

// placeAliases maps short names people type to the city they mean. "New York"
// alone also names the state, whose place tree is too large for one query.
var placeAliases = map[string]string{
	"new york":      "New York City",
	"new york, ny":  "New York City",
	"nyc":           "New York City",
	"ny":            "New York City",
	"la":            "Los Angeles",
	"l.a.":          "Los Angeles",
	"sf":            "San Francisco",
	"dc":            "Washington, D.C.",
	"d.c.":          "Washington, D.C.",
	"washington dc": "Washington, D.C.",
}

// placeName returns the place a typed name means, expanding a short name such
// as NYC to its city and a state's initials at the end, as in "Austin, TX", to
// the state. Every other name stays as typed.
func placeName(raw string) string {
	name := strings.TrimSpace(raw)
	if full, ok := placeAliases[strings.ToLower(name)]; ok {
		return full
	}
	head, last := name, ""
	if at := strings.LastIndexAny(name, " ,"); at > 0 {
		head, last = strings.TrimRight(name[:at], " ,"), name[at+1:]
	}
	comma := strings.Contains(name[len(head):], ",")
	if state, ok := stateInitials[strings.ToUpper(last)]; ok && head != "" && (comma || last == strings.ToUpper(last)) {
		return head + ", " + state
	}
	return name
}

// stateInitials are the postal initials of the states of the United States.
var stateInitials = map[string]string{
	"AL": "Alabama", "AK": "Alaska", "AZ": "Arizona", "AR": "Arkansas", "CA": "California",
	"CO": "Colorado", "CT": "Connecticut", "DE": "Delaware", "FL": "Florida", "GA": "Georgia",
	"HI": "Hawaii", "ID": "Idaho", "IL": "Illinois", "IN": "Indiana", "IA": "Iowa", "KS": "Kansas",
	"KY": "Kentucky", "LA": "Louisiana", "ME": "Maine", "MD": "Maryland", "MA": "Massachusetts",
	"MI": "Michigan", "MN": "Minnesota", "MS": "Mississippi", "MO": "Missouri", "MT": "Montana",
	"NE": "Nebraska", "NV": "Nevada", "NH": "New Hampshire", "NJ": "New Jersey", "NM": "New Mexico",
	"NY": "New York", "NC": "North Carolina", "ND": "North Dakota", "OH": "Ohio", "OK": "Oklahoma",
	"OR": "Oregon", "PA": "Pennsylvania", "RI": "Rhode Island", "SC": "South Carolina",
	"SD": "South Dakota", "TN": "Tennessee", "TX": "Texas", "UT": "Utah", "VT": "Vermont",
	"VA": "Virginia", "WA": "Washington", "WV": "West Virginia", "WI": "Wisconsin", "WY": "Wyoming",
}
