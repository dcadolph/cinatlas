// Package taste turns a plain-language mood into a set of discovery filters.
// Someone types "a feel-good movie with animals that go on an adventure" and
// gets back the genres, keyword themes, era, and quality floor that describe
// it, ready to hand to TMDB's discover endpoint. The lexicon does this with no
// model behind it, and no network call: the mapping is a hand-built vocabulary.
package taste

import (
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// TMDB movie genre ids, the stable identifiers the discover endpoint filters
// by. They never change, so hard-coding them keeps the lexicon self-contained.
const (
	genreAction      = 28
	genreAdventure   = 12
	genreAnimation   = 16
	genreComedy      = 35
	genreCrime       = 80
	genreDocumentary = 99
	genreDrama       = 18
	genreFamily      = 10751
	genreFantasy     = 14
	genreHistory     = 36
	genreHorror      = 27
	genreMusic       = 10402
	genreMystery     = 9648
	genreRomance     = 10749
	genreSciFi       = 878
	genreThriller    = 53
	genreWar         = 10752
	genreWestern     = 37
)

// Sort orders TMDB understands, named so the lexicon reads clearly.
const (
	sortPopular = "popularity.desc"
	sortVoted   = "vote_count.desc"
	sortRated   = "vote_average.desc"
	sortRecent  = "primary_release_date.desc"
)

// Intent is a structured reading of what a viewer asked for. Its zero value is
// a valid "anything popular" search; each matched phrase fills more of it in.
type Intent struct {
	// Genres are the TMDB genre ids the mood implies, combined as AND.
	Genres []int
	// ExcludeGenres are genre ids to filter out, such as horror on a
	// wholesome request.
	ExcludeGenres []int
	// Keywords are theme phrases to resolve to TMDB keyword ids, combined as
	// OR so any one of them qualifies a film.
	Keywords []string
	// MinRating is the lowest acceptable TMDB vote average, zero for any.
	MinRating float64
	// MinVotes is the lowest acceptable vote count, a proxy for how known and
	// vetted a film is.
	MinVotes int
	// YearFrom bounds the earliest release year, zero for no bound.
	YearFrom int
	// YearTo bounds the latest release year, zero for no bound.
	YearTo int
	// Sort is the TMDB ordering to request.
	Sort string
}

// rule maps trigger phrases to the intent fragment they contribute. A rule
// fires when any of its phrases appears in the lowercased query.
type rule struct {
	// phrases are the substrings that trigger the rule.
	phrases []string
	// genres are added to the intent when the rule fires.
	genres []int
	// exclude are added to the excluded genres when the rule fires.
	exclude []int
	// keywords are theme terms added when the rule fires.
	keywords []string
	// minRating raises the rating floor when higher than the current one.
	minRating float64
	// minVotes raises the vote-count floor when higher than the current one.
	minVotes int
	// yearFrom sets the earliest year when the rule fires.
	yearFrom int
	// yearTo sets the latest year when the rule fires.
	yearTo int
	// sort overrides the ordering when set.
	sort string
}

// lexicon is the hand-built vocabulary. Every matching rule contributes, so
// blended moods like "funny and scary" stack genres. Of two that set an
// order, the later one wins. Decades are read apart, by decades.
var lexicon = []rule{
	// Tone and feel. Feel-good leans comedy with warm-theme keywords rather than
	// the Family genre, which skews the results toward children's animation.
	{phrases: []string{"feel good", "feel-good", "feelgood", "heartwarming", "wholesome", "uplifting", "cozy", "cosy", "comforting", "comfort", "warm", "rainy day", "rainy-day", "curl up", "curled up"},
		genres: []int{genreComedy}, exclude: []int{genreHorror}, keywords: []string{"feel-good", "heartwarming"}},
	{phrases: []string{"sad", "tearjerker", "tearjerkers", "tear jerker", "cry", "emotional", "heartbreaking", "moving"},
		genres: []int{genreDrama}, keywords: []string{"tragedy", "melancholy"}},
	{phrases: []string{"funny", "hilarious", "laugh", "comedy", "comedies", "goofy", "silly", "lighthearted", "light-hearted"},
		genres: []int{genreComedy}},
	{phrases: []string{"dark", "gritty", "bleak", "grim"}, keywords: []string{"dark", "gritty"}},
	{phrases: []string{"feel-bad", "disturbing", "unsettling"}, keywords: []string{"disturbed", "unsettling"}},

	// Energy and action.
	{phrases: []string{"action", "explosions", "adrenaline", "high octane", "high-octane", "fast paced", "fast-paced"},
		genres: []int{genreAction}},
	{phrases: []string{"thriller", "thrillers", "suspense", "suspenseful", "edge of your seat", "tense", "gripping"},
		genres: []int{genreThriller}},
	{phrases: []string{"adventure", "adventures", "journey", "quest", "epic", "epics", "expedition"}, genres: []int{genreAdventure}, keywords: []string{"epic"}},
	{phrases: []string{"heist", "heists", "robbery"}, genres: []int{genreCrime}, keywords: []string{"heist"}},
	{phrases: []string{"revenge", "vengeance"}, keywords: []string{"revenge"}},
	{phrases: []string{"survival", "stranded"}, keywords: []string{"survival"}},

	// Romance and intimacy. Sexuality themes map plainly: someone asking for
	// affairs or queer stories gets them, nothing here is sanitized away.
	{phrases: []string{"romantic", "romance", "romances", "love story", "love stories", "date night"}, genres: []int{genreRomance}},
	{phrases: []string{"sexy", "steamy", "erotic", "sensual", "seductive", "sultry", "raunchy"},
		genres: []int{genreRomance}, keywords: []string{"erotic", "sensuality", "seduction"}},
	{phrases: []string{"cheating", "affair", "affairs", "infidelity", "adultery", "unfaithful"},
		keywords: []string{"affair", "adultery", "infidelity"}},
	{phrases: []string{"lesbian", "lesbians", "sapphic"}, keywords: []string{"lesbian", "lgbt"}},
	{phrases: []string{"gay", "queer", "lgbt", "lgbtq", "transgender"}, keywords: []string{"gay", "lgbt"}},
	{phrases: []string{"nudity", "nude", "naked"}, keywords: []string{"nudity"}},

	// Fear and the strange.
	{phrases: []string{"scary", "horror", "terrifying", "creepy", "frightening", "spooky", "haunting"},
		genres: []int{genreHorror}},
	{phrases: []string{"slasher", "slashers", "gory", "gruesome", "bloody"}, genres: []int{genreHorror}, keywords: []string{"slasher", "gore"}},
	{phrases: []string{"supernatural", "ghost", "ghosts", "haunted", "paranormal"}, genres: []int{genreHorror}, keywords: []string{"supernatural", "ghost"}},

	// Worlds and ideas.
	{phrases: []string{"sci-fi", "scifi", "science fiction", "space", "aliens", "futuristic", "dystopian", "cyberpunk"},
		genres: []int{genreSciFi}},
	{phrases: []string{"fantasy", "magic", "wizards", "dragons", "mythical"}, genres: []int{genreFantasy}},
	{phrases: []string{"mind bending", "mind-bending", "cerebral", "twist", "twisty", "psychological"},
		genres: []int{genreMystery}, keywords: []string{"plot twist", "psychological"}},
	{phrases: []string{"animated", "animation", "cartoon", "cartoons", "anime"}, genres: []int{genreAnimation}},
	{phrases: []string{"mystery", "mysteries", "whodunit", "whodunits", "detective", "detectives", "noir"}, genres: []int{genreMystery}},

	// People and places.
	{phrases: []string{"animals", "animal", "dogs", "dog", "cats", "pets", "wildlife"}, keywords: []string{"animal", "dog"}},
	{phrases: []string{"family", "kids", "children", "for the whole family"}, genres: []int{genreFamily}, exclude: []int{genreHorror}},
	{phrases: []string{"coming of age", "coming-of-age", "growing up", "teen"}, genres: []int{genreDrama}, keywords: []string{"coming-of-age"}},
	{phrases: []string{"superhero", "superheroes", "comic book", "comic-book"}, genres: []int{genreAction}, keywords: []string{"superhero", "based on comic"}},
	{phrases: []string{"war", "wartime", "soldiers", "battlefield"}, genres: []int{genreWar}},
	{phrases: []string{"western", "westerns", "cowboy", "cowboys", "wild west"}, genres: []int{genreWestern}},
	{phrases: []string{"musical", "musicals", "music", "singing", "band"}, genres: []int{genreMusic}},
	{phrases: []string{"true story", "true stories", "based on a true story", "real events", "biopic", "biopics", "biographical"},
		genres: []int{genreHistory}, keywords: []string{"based on true story", "biography"}},
	{phrases: []string{"documentary", "documentaries", "docu", "real life"}, genres: []int{genreDocumentary}},
	{phrases: []string{"crime", "gangster", "gangsters", "mafia", "mobster"}, genres: []int{genreCrime}},

	// Memorability and quality.
	{phrases: []string{"memorable", "iconic", "unforgettable", "classic", "classics", "timeless", "legendary"},
		minVotes: 3000, minRating: 7, sort: sortRated},
	{phrases: []string{"acclaimed", "award winning", "award-winning", "critically acclaimed", "masterpiece", "masterpieces", "best"},
		minRating: 7.5, minVotes: 1500, sort: sortRated},
	{phrases: []string{"underrated", "hidden gem", "hidden gems", "overlooked", "underappreciated"}, minRating: 7, minVotes: 200},
	{phrases: []string{"popular", "blockbuster", "blockbusters", "crowd pleaser", "crowd-pleaser", "mainstream"}, minVotes: 2000, sort: sortPopular},

	// Era.
	{phrases: []string{"classic", "classics", "old", "golden age", "black and white", "black-and-white"}, yearTo: 1979},
	{phrases: []string{"recent", "new", "modern", "latest"}, yearFrom: 2018, sort: sortRecent},
}

// eraNames holds phrases whose "new" or "old" is part of a name or a person,
// not when a film came out.
var eraNames = []string{"new york", "new zealand", "new orleans", "new mexico", "new jersey", "new england",
	"new hampshire", "new delhi", "new south wales", "new guinea", "new caledonia", "new year", "new years",
	"old man", "old men", "old woman", "old women", "old lady", "old ladies", "old people", "old couple",
	"old friend", "old friends", "old west", "old town", "old house", "old yeller"}

// decadeWords gives the first year of each decade people name in words.
var decadeWords = map[string]int{"twenties": 1920, "thirties": 1930, "forties": 1940, "fifties": 1950,
	"sixties": 1960, "seventies": 1970, "eighties": 1980, "nineties": 1990}

// decadePattern matches a decade in figures, such as 1980s, 80s, or 2010s.
var decadePattern = regexp.MustCompile(`^(19|20)?(\d0)s$`)

// ownAge holds the words before a decade that make it someone's age, as in "a
// woman in her thirties".
var ownAge = []string{"his", "her", "their", "my", "our", "your"}

// negations holds the words that turn the mood after them around.
var negations = []string{"not", "no", "non", "without", "never", "isnt", "arent", "nothing", "avoid"}

// negationFillers holds the words that may stand between a negation and the
// mood, as in "not too scary".
var negationFillers = []string{"too", "very", "so", "that", "really", "any", "a", "an", "overly"}

// baselineVotes keeps discovery from surfacing near-unrated obscurities when
// the query implies nothing about how known a film should be.
const baselineVotes = 200

// genreBreadth ranks how broad a genre is so a narrowing fallback keeps the
// most specific genre. Lower is more specific; genres absent here rank zero.
var genreBreadth = map[int]int{
	genreComedy: 3, genreDrama: 3,
	genreAction: 2, genreAdventure: 2, genreFamily: 2, genreThriller: 2,
}

// genreNames labels the genre ids the lexicon uses for display.
var genreNames = map[int]string{
	genreAction: "Action", genreAdventure: "Adventure", genreAnimation: "Animation",
	genreComedy: "Comedy", genreCrime: "Crime", genreDocumentary: "Documentary",
	genreDrama: "Drama", genreFamily: "Family", genreFantasy: "Fantasy",
	genreHistory: "History", genreHorror: "Horror", genreMusic: "Music",
	genreMystery: "Mystery", genreRomance: "Romance", genreSciFi: "Sci-Fi",
	genreThriller: "Thriller", genreWar: "War", genreWestern: "Western",
}

// Labels renders the intent as human-readable chips describing what the search
// looked for, so the viewer can see how their words were read.
func (i Intent) Labels() []string {
	var chips []string
	for _, g := range i.Genres {
		if name, ok := genreNames[g]; ok {
			chips = append(chips, name)
		}
	}
	chips = append(chips, i.Keywords...)
	switch {
	case i.YearFrom > 0 && i.YearTo > 0:
		chips = append(chips, era(i.YearFrom)+"–"+era(i.YearTo))
	case i.YearFrom > 0:
		chips = append(chips, era(i.YearFrom)+" and newer")
	case i.YearTo > 0:
		chips = append(chips, era(i.YearTo)+" and older")
	}
	if i.MinRating > 0 {
		chips = append(chips, "highly rated")
	}
	return chips
}

// era renders a year for a chip label.
func era(year int) string {
	return strconv.Itoa(year)
}

// Parse reads a mood query into an Intent using the lexicon alone. It always
// returns a usable Intent; an empty or unrecognized query yields a popular
// baseline rather than nothing.
func Parse(query string) Intent {
	q := normalizeText(query)
	dated := q
	for _, name := range eraNames {
		dated = strings.TrimSpace(strings.ReplaceAll(" "+dated+" ", " "+name+" ", " "))
	}
	from, to := decades(q)
	var intent Intent
	for _, r := range lexicon {
		isEra := r.yearFrom != 0 || r.yearTo != 0
		// A named decade says when better than "old" or "new" does.
		if isEra && from != 0 {
			continue
		}
		text := q
		if isEra {
			text = dated
		}
		said, refused := matchesAny(text, r.phrases)
		if refused && !said {
			for _, g := range r.genres {
				if genreBreadth[g] < 3 {
					intent.ExcludeGenres = append(intent.ExcludeGenres, g)
				}
			}
		}
		if !said {
			continue
		}
		intent.Genres = append(intent.Genres, r.genres...)
		intent.ExcludeGenres = append(intent.ExcludeGenres, r.exclude...)
		intent.Keywords = append(intent.Keywords, r.keywords...)
		if r.minRating > intent.MinRating {
			intent.MinRating = r.minRating
		}
		if r.minVotes > intent.MinVotes {
			intent.MinVotes = r.minVotes
		}
		if r.yearFrom != 0 {
			intent.YearFrom = r.yearFrom
		}
		if r.yearTo != 0 {
			intent.YearTo = r.yearTo
		}
		if r.sort != "" {
			intent.Sort = r.sort
		}
	}
	if from != 0 {
		intent.YearFrom, intent.YearTo = from, to
	}
	// "A modern classic" asks for both ends at once. The praise stands and the
	// years, which no film could meet, do not.
	if intent.YearTo != 0 && intent.YearFrom > intent.YearTo {
		intent.YearFrom, intent.YearTo, intent.Sort = 0, 0, sortRated
	}
	return normalize(intent)
}

// decades returns the years a query's decades span, from the first named to
// the last, or zeros when it names none. The 20s in figures could be either
// century's, so they are not read.
func decades(query string) (from, to int) {
	words := strings.Fields(query)
	for i, w := range words {
		if i > 0 && slices.Contains(ownAge, words[i-1]) {
			continue
		}
		start := decadeWords[w]
		if m := decadePattern.FindStringSubmatch(w); m != nil {
			century := m[1]
			if century == "" && m[2] >= "30" {
				century = "19"
			}
			if century == "" && m[2] <= "10" {
				century = "20"
			}
			if century != "" {
				start, _ = strconv.Atoi(century + m[2]) //nolint:errcheck // Four digits always parse.
			}
		}
		if start == 0 {
			continue
		}
		if from == 0 || start < from {
			from = start
		}
		to = max(to, start+9)
	}
	return from, to
}

// normalize dedupes genre and keyword lists, drops excluded genres from the
// included set, and fills sensible defaults so the Intent is ready to query.
func normalize(intent Intent) Intent {
	excluded := make(map[int]bool, len(intent.ExcludeGenres))
	for _, g := range intent.ExcludeGenres {
		excluded[g] = true
	}
	intent.Genres = dedupeInts(intent.Genres, excluded)
	// Order most-specific first so a narrowing fallback keeps the distinctive
	// genre (Romance) over a broad one (Comedy).
	sort.SliceStable(intent.Genres, func(i, j int) bool {
		return genreBreadth[intent.Genres[i]] < genreBreadth[intent.Genres[j]]
	})
	intent.ExcludeGenres = dedupeInts(intent.ExcludeGenres, nil)
	intent.Keywords = dedupeStrings(intent.Keywords)
	// Default to the most-voted films so a mood returns titles people actually
	// know and watched, not whatever spiked in popularity this week.
	if intent.Sort == "" {
		intent.Sort = sortVoted
	}
	if intent.MinVotes < baselineVotes {
		intent.MinVotes = baselineVotes
	}
	return intent
}

// matchesAny reports whether the normalized query says any phrase as a whole
// word or phrase, so "war" does not fire inside "warm", and whether it says
// one only to refuse it, as in "not scary".
func matchesAny(query string, phrases []string) (said, refused bool) {
	words := strings.Fields(query)
	for _, p := range phrases {
		want := strings.Fields(normalizeText(p))
		for at := 0; at+len(want) <= len(words); at++ {
			if !slices.Equal(words[at:at+len(want)], want) {
				continue
			}
			if negated(words[:at]) {
				refused = true
			} else {
				said = true
			}
		}
	}
	return said, refused
}

// negated reports whether the words before a mood turn it around.
func negated(before []string) bool {
	for len(before) > 0 && slices.Contains(negationFillers, before[len(before)-1]) {
		before = before[:len(before)-1]
	}
	return len(before) > 0 && slices.Contains(negations, before[len(before)-1])
}

// normalizeText lowercases and reduces a string to space-separated words,
// turning punctuation and hyphens into spaces so "feel-good", "feel good", and
// "action, sexy" all match cleanly. An apostrophe goes without a space, so
// "90's" is "90s".
func normalizeText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range strings.ToLower(s) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
		case r == '\'' || r == '\u2019':
		default:
			b.WriteRune(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// dedupeInts returns the unique values in order, skipping any in drop.
func dedupeInts(in []int, drop map[int]bool) []int {
	seen := make(map[int]bool, len(in))
	var out []int
	for _, v := range in {
		if seen[v] || drop[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// dedupeStrings returns the unique values in sorted order for a stable query.
func dedupeStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	var out []string
	for _, v := range in {
		if seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}
