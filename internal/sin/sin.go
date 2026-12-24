// Package sin runs the adults-only discovery lens over mainstream cinema.
// Candidates are selected by sexual-theme keyword tags, never by rating alone,
// then each film's full tag set is scored so the shelf ranks by heat. The
// vocabulary holds no violence, so a war film rated R for combat cannot enter:
// it carries none of the tags discovery selects on and scores zero besides.
package sin

import (
	"fmt"
	"sort"

	"github.com/dcadolph/cinatlas/internal/tmdb"
)

// DefaultMinScore is the bar a film must clear on the general shelf: at least
// one anchor tag. Chips can raise it or waive it for theme shelves.
const DefaultMinScore = 2

// sortVoted ranks by TMDB vote count, favoring the canon over whatever spiked
// in popularity this week.
const sortVoted = "vote_count.desc"

// genreFamily is the TMDB Family genre id, excluded from every sin query.
const genreFamily = 10751

// genreComedy is the TMDB Comedy genre id. Comedies live only on the Sex
// Comedy shelf, so a teen romp never ranks beside erotic cinema.
const genreComedy = 35

// anchors are keyword tags allowed to select a film on their own, weighted by
// how explicit and how central sex is in a film carrying the tag. Comedy and
// voyeurism tags weigh least, since fans add them to films with little on
// screen.
var anchors = map[string]int{
	"erotica":             5,
	"softcore":            5,
	"unsimulated sex":     5,
	"erotic thriller":     4,
	"sexploitation":       4,
	"bdsm":                3,
	"eroticism":           3,
	"full frontal nudity": 3,
	"female nudity":       2,
	"male nudity":         2,
	"nudity":              2,
	"sex scene":           2,
	"stripper":            2,
	"striptease":          2,
	"sex comedy":          1,
	"voyeurism":           1,
}

// boosters are keyword tags that sharpen the ranking but never qualify a film
// alone, so a chaste drama about an affair stays off the general shelf. They
// add one point in total, however many a film carries, so fans tagging an
// affair five ways never outrank what is on screen.
var boosters = map[string]bool{
	"adultery":             true,
	"affair":               true,
	"extramarital affair":  true,
	"forbidden love":       true,
	"gay relationship":     true,
	"infidelity":           true,
	"lesbian relationship": true,
	"lust":                 true,
	"one night stand":      true,
	"seduction":            true,
	"sensuality":           true,
	"sexuality":            true,
	"skinny dipping":       true,
	"strip club":           true,
}

// AnchorTerms returns every anchor tag name, sorted, ready to resolve into a
// discovery keyword filter.
func AnchorTerms() []string {
	terms := make([]string, 0, len(anchors))
	for term := range anchors {
		terms = append(terms, term)
	}
	sort.Strings(terms)
	return terms
}

// strongAnchor is the weight at which one anchor alone carries a film onto
// the opening shelf.
const strongAnchor = 4

// Score rates a film's keyword tags against the vocabulary. Boosters count
// only when an anchor is present, so theme-adjacent dramas score zero and the
// heat ordering stays honest.
func Score(keywords []string) int {
	return heat(keywords).score
}

// heatScore is a film's heat with the facts the shelf rules read from it.
type heatScore struct {
	// score is the anchor weights plus at most one booster point.
	score int
	// peak is the strongest single anchor weight, which breaks score ties in
	// favor of the more explicit film.
	peak int
	// anchors counts the different anchor tags the film carries.
	anchors int
}

// heat scores a film's keyword tags.
func heat(keywords []string) heatScore {
	var h heatScore
	boosted := false
	for _, k := range keywords {
		weight := anchors[k]
		if weight > 0 {
			h.anchors++
		}
		h.score += weight
		h.peak = max(h.peak, weight)
		boosted = boosted || boosters[k]
	}
	if h.score == 0 {
		return heatScore{}
	}
	if boosted {
		h.score++
	}
	return h
}

// strong reports whether the score rests on one anchor of weight
// strongAnchor or more, or on two different anchors. Boosters never count.
func (h heatScore) strong() bool {
	return h.peak >= strongAnchor || h.anchors >= 2
}

// Chip is one curated shelf behind the devil: a label, the keyword terms its
// discovery ORs together, and the filters that shape it.
type Chip struct {
	// Slug identifies the chip in the URL.
	Slug string
	// Label is the shelf name shown on the page.
	Label string
	// Blurb is the one-line pitch under the active shelf.
	Blurb string
	// Terms are the keyword terms discovery ORs together.
	Terms []string
	// CertificationGTE pins a US certification floor, empty for none.
	CertificationGTE string
	// YearFrom bounds the earliest release year, zero for none.
	YearFrom int
	// YearTo bounds the latest release year, zero for none.
	YearTo int
	// MinVotes is the vote-count floor keeping obscurities off the shelf.
	MinVotes int
	// MinScore is the keep bar; zero trusts the chip's terms and only ranks.
	MinScore int
	// Comedy makes the shelf comedies only. Every other shelf leaves them out.
	Comedy bool
}

// chips is the curated shelf list, in display order.
var chips = []Chip{{
	Slug:     "steamy",
	Label:    "Steamy",
	Blurb:    "Eroticism played straight, arthouse to multiplex.",
	Terms:    []string{"eroticism", "erotica", "sex scene"},
	MinVotes: 300,
	MinScore: DefaultMinScore,
}, {
	Slug:     "erotic-thriller",
	Label:    "Erotic Thriller",
	Blurb:    "Neon, saxophone, and someone who should not be trusted.",
	Terms:    []string{"erotic thriller"},
	MinVotes: 100,
	MinScore: DefaultMinScore,
}, {
	Slug:     "sleaze",
	Label:    "Grindhouse Sleaze",
	Blurb:    "Exploitation and softcore from the drive-in era.",
	Terms:    []string{"sexploitation", "softcore"},
	YearTo:   1989,
	MinVotes: 20,
	MinScore: DefaultMinScore,
}, {
	Slug:             "nc-17",
	Label:            "NC-17 Club",
	Blurb:            "The rating studios dread, worn here like a medal.",
	Terms:            []string{"eroticism", "female nudity", "male nudity", "nudity", "sex scene"},
	CertificationGTE: "NC-17",
	MinVotes:         50,
	MinScore:         DefaultMinScore,
}, {
	Slug:     "unsimulated",
	Label:    "Unsimulated",
	Blurb:    "Festival scandals where nobody was pretending.",
	Terms:    []string{"unsimulated sex"},
	MinVotes: 50,
	MinScore: DefaultMinScore,
}, {
	Slug:     "affairs",
	Label:    "Forbidden Affairs",
	Blurb:    "Cheating hearts and the wreckage they leave.",
	Terms:    []string{"adultery", "affair", "extramarital affair", "infidelity"},
	MinVotes: 300,
}, {
	Slug:     "queer",
	Label:    "Queer Desire",
	Blurb:    "Desire across the spectrum, ranked by heat.",
	Terms:    []string{"lgbt", "lesbian relationship", "gay relationship"},
	MinVotes: 300,
}, {
	Slug:     "sex-comedy",
	Label:    "Sex Comedy",
	Blurb:    "Raunchy comedies where the joke is sex.",
	Terms:    []string{"sex comedy"},
	MinVotes: 300,
	Comedy:   true,
}}

// Chips returns the curated shelves in display order.
func Chips() []Chip {
	return chips
}

// ChipBySlug returns the chip with the given slug.
func ChipBySlug(slug string) (Chip, bool) {
	for _, c := range chips {
		if c.Slug == slug {
			return c, true
		}
	}
	return Chip{}, false
}

// PersonQuery builds the query behind a person's devil: their billed films
// carrying anchor tags, every one of them, gated at the default bar and ranked by heat. No vote
// floor applies, since an actor's obscure sleaze is half the fun.
func PersonQuery(personID int) Query {
	return Query{
		Terms: AnchorTerms(),
		Discover: tmdb.DiscoverQuery{
			WithCast: []int{personID},
			SortBy:   sortVoted,
		},
		MinScore: DefaultMinScore,
		All:      true,
	}
}

// roomMinVotes is the vote floor on the room's opening shelf, so a visitor
// lands on films they may have heard of.
const roomMinVotes = 300

// roomMinScore is the opening shelf's score bar, one above the default, so a
// single mild tag never opens the room.
const roomMinScore = 3

// RoomQuery builds the shelf the back room opens on before any search, and
// the one an empty search returns: every anchor tag, a raised bar, strong
// anchors required, and comedies left to their own shelf. Every film that
// qualifies is on it.
func RoomQuery() Query {
	return Query{
		Terms: AnchorTerms(),
		Discover: tmdb.DiscoverQuery{
			WithoutGenres: []int{genreComedy},
			VoteCountGTE:  roomMinVotes,
			SortBy:        sortVoted,
		},
		MinScore: roomMinScore,
		Strong:   true,
		All:      true,
	}
}

// Query converts the chip into a runnable sin query for every film that
// belongs on its shelf.
func (c Chip) Query() Query {
	q := Query{
		Terms: c.Terms,
		Discover: tmdb.DiscoverQuery{
			CertificationGTE: c.CertificationGTE,
			VoteCountGTE:     c.MinVotes,
			SortBy:           sortVoted,
		},
		MinScore: c.MinScore,
		All:      true,
	}
	if c.Comedy {
		q.Discover.WithGenres = []int{genreComedy}
	} else {
		q.Discover.WithoutGenres = []int{genreComedy}
	}
	if c.YearFrom > 0 {
		q.Discover.ReleaseDateGTE = fmt.Sprintf("%04d-01-01", c.YearFrom)
	}
	if c.YearTo > 0 {
		q.Discover.ReleaseDateLTE = fmt.Sprintf("%04d-12-31", c.YearTo)
	}
	return q
}
