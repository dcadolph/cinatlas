package wikipedia

import (
	"context"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/dcadolph/cinatlas/internal/model"
)

// CategoryLocator finds the places a film's Wikipedia categories say it was
// shot in.
type CategoryLocator interface {
	ShotIn(ctx context.Context, articleTitle string) ([]model.Location, error)
}

// CategoryLocatorFunc adapts a function to the CategoryLocator interface.
type CategoryLocatorFunc func(ctx context.Context, articleTitle string) ([]model.Location, error)

// ShotIn calls the underlying function.
func (f CategoryLocatorFunc) ShotIn(ctx context.Context, articleTitle string) ([]model.Location, error) {
	return f(ctx, articleTitle)
}

// shotInPrefixes open the category names that record where a title was shot.
var shotInPrefixes = []string{
	"Category:Films shot in ",
	"Category:Television shows filmed in ",
	"Category:Television shows shot in ",
}

// ShotIn returns the places named by the article's "Films shot in" and
// "Television shows filmed in" categories that the article's own text backs,
// resolved to coordinates. Editors sometimes file a film under the places its
// story visits, so a category counts only when a sentence outside the plot
// names its place as where shooting happened. Places without coordinates are
// dropped. It returns nothing, without error, for a blank title or an article
// with no such category.
func (c *HTTPClient) ShotIn(ctx context.Context, articleTitle string) ([]model.Location, error) {
	articleTitle = strings.TrimSpace(articleTitle)
	if articleTitle == "" {
		return nil, nil
	}
	var out struct {
		Parse struct {
			Categories []struct {
				Category string `json:"category"`
				Hidden   bool   `json:"hidden"`
			} `json:"categories"`
			Wikitext string `json:"wikitext"`
		} `json:"parse"`
	}
	q := url.Values{
		"action": {"parse"}, "page": {articleTitle}, "prop": {"categories|wikitext"},
		"format": {"json"}, "formatversion": {"2"}, "redirects": {"1"},
	}
	if err := c.get(ctx, q, &out); err != nil {
		return nil, err
	}
	var text string
	var places []string
	for _, cat := range out.Parse.Categories {
		if cat.Hidden {
			continue
		}
		place, ok := shotInPlace("Category:" + strings.ReplaceAll(cat.Category, "_", " "))
		if !ok {
			continue
		}
		if text == "" {
			text = backingText(out.Parse.Wikitext)
		}
		if filmedNamed(text, place) {
			places = append(places, place)
		}
	}
	if len(places) == 0 {
		return nil, nil
	}
	if len(places) > maxPlaceTitles {
		places = places[:maxPlaceTitles]
	}
	locations, err := c.coordinates(ctx, places, true)
	if err != nil {
		return nil, err
	}
	link := ArticleURL(articleTitle, "")
	for i := range locations {
		locations[i].SourceURL = link
	}
	return locations, nil
}

var (
	// categoryLink matches a category tag, whose own words would otherwise
	// back the category.
	categoryLink = regexp.MustCompile(`\[\[\s*[Cc]ategory\s*:[^\]]*\]\]`)

	// hiddenComment matches a note to editors, which no reader sees.
	hiddenComment = regexp.MustCompile(`(?s)<!--.*?-->`)

	// headingLine matches a section heading and captures its words.
	headingLine = regexp.MustCompile(`(?m)^==+\s*(.*?)\s*==+\s*$`)

	// storySection matches the heading of a section that retells the story,
	// where "shot" is more often a gunshot than a camera.
	storySection = regexp.MustCompile(`(?i)^(plot|synopsis|premise|story|summary|plot summary|storyline|cast)$`)

	// shootWord marks a sentence that speaks of the shoot at all. It is too
	// loose to place a link on its own, but a place the categories already
	// name as shot there needs only a sentence like this to agree.
	shootWord = regexp.MustCompile(`(?i)\b(filmed|filming|shot|shoot|shooting|locations?|photography)\b`)

	// storyLead, just before a place, makes it where the story happens.
	storyLead = regexp.MustCompile(`(?i)\b(set|takes? place|took place|story|depict\w*|portray\w*|travel\w*)\b`)

	// otherEvent, before a place with no word of the shoot between them, makes
	// it where the film was shown or run from, not where it was shot.
	otherEvent = regexp.MustCompile(`(?i)\b(premiere\w*|screened|screenings?|released|festival|offices?|` +
		`headquarter\w*|born)\b`)

	// eventHere, just after a place, does the same.
	eventHere = regexp.MustCompile(`(?i)^\W*(?:(?:world|international) )?((film )?festival|premiere|offices?|headquarters|screenings?)\b`)
)

// ShootText returns an article's wikitext as the plain text CategoryBacked
// reads: without its category tags or the sections that retell the story.
func ShootText(wikitext string) string {
	return backingText(wikitext)
}

// CategoryBacked reports whether an article's ShootText agrees a title was
// shot at the place of a "shot in" category, by the name the category gives
// the place or by the place's own label. The category is named without its
// "Category:" part.
func CategoryBacked(text, category, label string) bool {
	if place, ok := shotInPlace("Category:" + category); ok && filmedNamed(text, place) {
		return true
	}
	return filmedNamed(text, label)
}

// ShotAtName reports whether an article's ShootText names a place by name, as
// written and as whole words, in a sentence that agrees a title was shot there.
func ShotAtName(text, name string) bool {
	return filmedNamedWhole(text, name)
}

// backingText returns the article as plain text, without its category tags
// or the sections that retell the story.
func backingText(wikitext string) string {
	text, _ := plainText(storyless(wikitext))
	return text
}

// storyless returns the article's wikitext without its category tags, its
// hidden comments, or the sections that retell the story.
func storyless(wikitext string) string {
	wikitext = categoryLink.ReplaceAllString(hiddenComment.ReplaceAllString(wikitext, ""), "")
	var b strings.Builder
	for _, s := range sections(wikitext) {
		if s.story == "" {
			b.WriteString(wikitext[s.start:s.end])
		}
	}
	return b.String()
}

// section is one heading of an article and the text under it, up to the next
// heading of any level. The text before the first heading is one too.
type section struct {
	// story is the heading that makes the section part of the story, its own
	// or that of the section it sits in. It is empty for the rest.
	story string
	// start is where the heading begins and body where the text under it does.
	start, body int
	// end is where the next heading begins.
	end int
}

// sections splits an article at its headings. A section inside one that
// retells the story, such as "Act one" under "Plot", is part of the story.
func sections(wikitext string) []section {
	out := []section{{}}
	story, storyLevel := "", 0
	for _, m := range headingLine.FindAllStringSubmatchIndex(wikitext, -1) {
		out[len(out)-1].end = m[0]
		line, heading := wikitext[m[0]:m[1]], wikitext[m[2]:m[3]]
		level := len(line) - len(strings.TrimLeft(line, "="))
		if story != "" && level <= storyLevel {
			story = ""
		}
		own := story
		if storySection.MatchString(heading) {
			own = heading
			if story == "" {
				story, storyLevel = heading, level
			}
		}
		out = append(out, section{story: own, start: m[0], body: m[1]})
	}
	out[len(out)-1].end = len(wikitext)
	return out
}

// filmedNamed reports whether text names place in a sentence that agrees it
// was shot there: one that puts shooting there, or one that speaks of the
// shoot and does not make the place where the story happens. A name with a
// qualifier, such as "Victoria (state)" or "Durham, North Carolina", also
// counts by the part before it.
func filmedNamed(text, place string) bool {
	full, _, _ := strings.Cut(place, " (")
	full = strings.TrimSpace(full)
	names := []string{full}
	if short, _, ok := strings.Cut(full, ","); ok {
		names = append(names, strings.TrimSpace(short))
	}
	for _, name := range names {
		if filmedNamedWhole(text, name) {
			return true
		}
	}
	return false
}

// filmedNamedWhole reports whether text names a place by name, as written,
// in a sentence that agrees it was shot there.
func filmedNamedWhole(text, name string) bool {
	if name == "" {
		return false
	}
	for from := 0; ; {
		at := strings.Index(text[from:], name)
		if at < 0 {
			return false
		}
		at += from
		end := at + len(name)
		if wordEdges(text, at, end) &&
			(filmedAt(text, at) && !undoneAfter(text[end:]) || shootNear(text, at, end)) {
			return true
		}
		from = end
	}
}

// shootNear reports whether the sentence holding text[at:end] speaks of the
// shoot, with nothing before the place saying the shoot did not happen and
// nothing just before it making it the story's or the place of something else,
// such as a premiere.
func shootNear(text string, at, end int) bool {
	start := sentenceStart(text, at)
	stop := len(text)
	if m := sentenceEnd.FindStringIndex(text[end:]); m != nil {
		stop = end + m[0]
	}
	if notFilmed.MatchString(text[start:at]) || storyLead.MatchString(text[max(start, at-lookBack):at]) {
		return false
	}
	lead := text[start:at]
	if m := otherEvent.FindAllStringIndex(lead, -1); m != nil && !shootWord.MatchString(lead[m[len(m)-1][1]:]) {
		return false
	}
	if eventHere.MatchString(text[end:stop]) {
		return false
	}
	return shootWord.MatchString(text[start:stop])
}

// wordEdges reports whether text[at:end] stands as whole words.
func wordEdges(text string, at, end int) bool {
	before, _ := utf8.DecodeLastRuneInString(text[:at])
	after, _ := utf8.DecodeRuneInString(text[end:])
	inWord := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	return (at == 0 || !inWord(before)) && (end == len(text) || !inWord(after))
}

// shotInPlace returns the place a shot-in category names, such as "Mexico
// City" for "Category:Films shot in Mexico City", and whether the category is
// one. A leading "the" is dropped, so "the Philippines" asks for the
// Philippines article.
func shotInPlace(category string) (string, bool) {
	for _, prefix := range shotInPrefixes {
		place, ok := strings.CutPrefix(category, prefix)
		if !ok {
			continue
		}
		place = strings.TrimSpace(strings.TrimPrefix(place, "the "))
		return place, place != ""
	}
	return "", false
}
