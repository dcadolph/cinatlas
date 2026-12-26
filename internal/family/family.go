// Package family models family viewing profiles and scores films against them.
package family

import (
	"fmt"
	"sort"
	"strings"
)

// Trigger is the crowdsourced answer for one content topic on one film.
type Trigger int

const (
	// TriggerUnknown means the topic has no data on record for the film.
	TriggerUnknown Trigger = iota
	// TriggerNo means the topic is flagged as not present in the film.
	TriggerNo
	// TriggerYes means the topic is flagged as present in the film.
	TriggerYes
)

// Member is one person in a family profile with their viewing constraints.
type Member struct {
	// Name labels the member in results, such as "Sam" or "the 6 year old".
	Name string `json:"name"`
	// Ceiling is the highest US certification the member may watch, empty for no limit.
	Ceiling string `json:"ceiling,omitempty"`
	// HardVetoes lists content topic keys that disqualify a film outright.
	HardVetoes []string `json:"hard,omitempty"`
	// SoftVetoes lists genre names that penalize a film in ranking without excluding it.
	SoftVetoes []string `json:"soft,omitempty"`
	// Favorites lists actors whose films the member would gladly watch, which lift a film
	// in ranking but never past a film with fewer soft veto hits.
	Favorites []Favorite `json:"fav,omitempty"`
	// Directors lists directors whose films the member would gladly watch, ranked like
	// favorite actors.
	Directors []Favorite `json:"dir,omitempty"`
	// Genres lists genre names the member enjoys, which lift a film in ranking below
	// favorite people and never past a film with fewer soft veto hits.
	Genres []string `json:"like,omitempty"`
}

// Favorite is one person a member likes to see on screen or behind the camera.
type Favorite struct {
	// ID is the TMDB person identifier, which stays stable where names collide.
	ID int `json:"id"`
	// Name is the display name shown in the builder and on matching results.
	Name string `json:"name"`
}

// Profile is a named set of members whose constraints a film must satisfy together.
type Profile struct {
	// Version is the schema version carried in share links.
	Version int `json:"v"`
	// Name labels the profile, such as "weeknight crew".
	Name string `json:"name,omitempty"`
	// Members lists everyone the film must fit.
	Members []Member `json:"members"`
}

// FilmFacts holds the per-film inputs the fit engine evaluates.
type FilmFacts struct {
	// Title is the display title carried through to ranking consumers.
	Title string
	// Certification is the US certification, empty when unknown.
	Certification string
	// CertificationMissing reports the rating lookup failed, so ceilings are unchecked
	// rather than known to have no rating.
	CertificationMissing bool
	// Genres lists the film's genre names.
	Genres []string
	// Triggers maps content topic keys to their crowdsourced state.
	Triggers map[string]Trigger
	// TriggersMissing reports the trigger lookup failed, so hard vetoes are unchecked
	// rather than known to have no data.
	TriggersMissing bool
	// SubscriptionHits counts availability entries the family's services already cover.
	SubscriptionHits int
	// Popularity is the TMDB popularity used as the final ranking tiebreaker.
	Popularity float64
	// Cast lists the TMDB person identifiers of the billed cast, empty when not fetched.
	Cast []int
	// Directors lists the TMDB person identifiers of the directors, empty when not fetched.
	Directors []int
}

// FitResult reports whether a film fits a profile and why.
type FitResult struct {
	// Passed reports whether every member's hard constraints are satisfied.
	Passed bool
	// Failures lists the reasons the film was excluded, one per member and constraint.
	Failures []string
	// Unverified says in plain words why a rating or the content could not be
	// checked.
	Unverified []string
	// Unanswered lists the hard veto topics nobody has answered for the film.
	Unanswered []string
	// Penalty counts soft veto hits across members; lower ranks earlier.
	Penalty int
	// Boost counts members' favorite actors and directors found on the film; higher
	// ranks earlier among equal penalties.
	Boost int
	// GenreBoost counts members' liked genres on the film; higher ranks earlier among
	// equal penalties and boosts.
	GenreBoost int
	// Favored names each favorite found on the film and whose favorite it is.
	Favored []string
}

// Ranked pairs a film's facts with its fit result for ordering.
type Ranked struct {
	// Facts holds the film inputs used by the ranking tiebreakers.
	Facts FilmFacts
	// Result is the fit outcome used for the primary ordering.
	Result FitResult
}

// ContentUnchecked is the unverified reason for a film whose content lookup failed.
const ContentUnchecked = "Content not checked yet"

// RatingUnknown is the unverified reason for a film with no known rating.
const RatingUnknown = "No rating on record"

// RatingUnchecked is the unverified reason for a film whose rating lookup failed.
const RatingUnchecked = "Rating not checked yet"

// certRanks orders US certifications from mildest to strictest. X is the label
// NC-17 replaced.
var certRanks = map[string]int{"G": 1, "PG": 2, "PG-13": 3, "R": 4, "NC-17": 5, "X": 5}

// Fit evaluates a film's facts against every member of the profile. A film passes
// when its certification is at or under every member's ceiling and no member's hard
// veto topic is flagged present. Constraints with no data land in Unverified or
// Unanswered rather than silently passing. Favorites never change whether a film passes.
func Fit(p Profile, f FilmFacts) FitResult {
	res := FitResult{Passed: true}
	res.Boost, res.GenreBoost, res.Favored = Favored(p, f)
	filmRank := certRank(f.Certification)
	seen := map[string]bool{}
	for _, m := range p.Members {
		if ceil := certRank(m.Ceiling); ceil > 0 {
			switch {
			case filmRank == 0:
				if !seen["cert"] {
					seen["cert"] = true
					why := RatingUnknown
					if f.CertificationMissing {
						why = RatingUnchecked
					}
					res.Unverified = append(res.Unverified, why)
				}
			case filmRank > ceil:
				res.Passed = false
				res.Failures = append(res.Failures, fmt.Sprintf("Fails %s: rated %s, ceiling %s",
					m.Name, normCert(f.Certification), normCert(m.Ceiling)))
			}
		}
		for _, topic := range m.HardVetoes {
			switch f.Triggers[topic] {
			case TriggerYes:
				res.Passed = false
				res.Failures = append(res.Failures, fmt.Sprintf("Fails %s: %s", m.Name, topic))
			case TriggerUnknown:
				switch {
				case f.TriggersMissing && !seen["unchecked"]:
					seen["unchecked"] = true
					res.Unverified = append(res.Unverified, ContentUnchecked)
				case !f.TriggersMissing && !seen[topic]:
					seen[topic] = true
					res.Unanswered = append(res.Unanswered, topic)
				}
			}
		}
		for _, g := range m.SoftVetoes {
			for _, fg := range f.Genres {
				if strings.EqualFold(g, fg) {
					res.Penalty++
				}
			}
		}
	}
	return res
}

// Favored counts the members' favorites found on the film, people and liked genres
// apart, and names each match: an actor in the cast ("Tom Hanks for Sam"), a director
// ("Greta Gerwig (director) for Sam"), or a liked genre ("Comedy for Sam"). Each
// member's matches list actors, then directors, then genres. A favorite two members
// share counts once for each.
func Favored(p Profile, f FilmFacts) (people, genres int, names []string) {
	inCast := idSet(f.Cast)
	directed := idSet(f.Directors)
	for _, m := range p.Members {
		for _, fav := range m.Favorites {
			if fav.ID != 0 && inCast[fav.ID] {
				people++
				names = append(names, fmt.Sprintf("%s for %s", fav.Name, m.Name))
			}
		}
		for _, fav := range m.Directors {
			if fav.ID != 0 && directed[fav.ID] {
				people++
				names = append(names, fmt.Sprintf("%s (director) for %s", fav.Name, m.Name))
			}
		}
		for _, g := range m.Genres {
			for _, fg := range f.Genres {
				if strings.EqualFold(g, fg) {
					genres++
					names = append(names, fmt.Sprintf("%s for %s", fg, m.Name))
				}
			}
		}
	}
	return people, genres, names
}

// idSet returns the ids as a membership set.
func idSet(ids []int) map[int]bool {
	set := make(map[int]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set
}

// Rank orders films by fewest soft veto penalties, then most favorite people on the
// film, then most liked genres, then most availability already covered by the
// family's services, then TMDB popularity.
func Rank(list []Ranked) {
	sort.SliceStable(list, func(i, j int) bool { return Less(list[i], list[j]) })
}

// Less reports whether a ranks before b: fewer penalties, more favorite people, more
// liked genres, more subscription hits, then higher popularity. Penalties compare
// first and alone, so no number of favorites lifts a film past one with fewer soft
// veto hits, and a member's veto always outranks another member's favorite. A
// favorite actor or director outranks any number of liked genres, since one broad
// genre would otherwise bury every film by a chosen person.
func Less(a, b Ranked) bool {
	if a.Result.Penalty != b.Result.Penalty {
		return a.Result.Penalty < b.Result.Penalty
	}
	if a.Result.Boost != b.Result.Boost {
		return a.Result.Boost > b.Result.Boost
	}
	if a.Result.GenreBoost != b.Result.GenreBoost {
		return a.Result.GenreBoost > b.Result.GenreBoost
	}
	if a.Facts.SubscriptionHits != b.Facts.SubscriptionHits {
		return a.Facts.SubscriptionHits > b.Facts.SubscriptionHits
	}
	return a.Facts.Popularity > b.Facts.Popularity
}

// HasHardVetoes reports whether any member has a hard veto topic.
func (p Profile) HasHardVetoes() bool {
	for _, m := range p.Members {
		if len(m.HardVetoes) > 0 {
			return true
		}
	}
	return false
}

// LowestCeiling returns the strictest certification ceiling across members, empty
// when no member has one.
func (p Profile) LowestCeiling() string {
	low, out := 0, ""
	for _, m := range p.Members {
		if r := certRank(m.Ceiling); r > 0 && (low == 0 || r < low) {
			low, out = r, normCert(m.Ceiling)
		}
	}
	return out
}

// certRank returns the severity rank of a US certification, zero when unrecognized.
func certRank(s string) int {
	return certRanks[normCert(s)]
}

// normCert uppercases and trims a certification so lookups tolerate loose input.
func normCert(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	switch s {
	case "PG13":
		return "PG-13"
	case "NC17":
		return "NC-17"
	}
	return s
}
