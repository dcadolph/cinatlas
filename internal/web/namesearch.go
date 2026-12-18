package web

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/dcadolph/cinatlas/internal/model"
)

// maxNamedPeople caps the people a name search gives their own film row.
const maxNamedPeople = 3

// maxPersonFilms caps one person's row of films and shows on the search page.
const maxPersonFilms = 20

// personFilms is a person a search named, with their best-known films and
// shows.
type personFilms struct {
	// Person is the matched person, as the search found them.
	Person model.Person
	// Films are the person's films and shows, best known first.
	Films []filmCard
	// DoesBoth reports that the person both acts and directs in these films,
	// so each card names the role.
	DoesBoth bool
}

// filmCard is one poster in a person's row of films and shows.
type filmCard struct {
	// Path is the title's page on the site.
	Path string
	// Title is the film or show's title.
	Title string
	// Year is the release year, zero when unknown.
	Year int
	// PosterURL is the poster image, empty when there is none.
	PosterURL string
	// Role names the person's part: Actor, Director, both, or the crew job.
	Role string
}

// nameFolder strips the accents a typed name commonly drops, so "Penelope"
// matches "Penélope".
var nameFolder = strings.NewReplacer(
	"á", "a", "à", "a", "â", "a", "ä", "a", "ã", "a", "å", "a",
	"é", "e", "è", "e", "ê", "e", "ë", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i",
	"ó", "o", "ò", "o", "ô", "o", "ö", "o", "õ", "o", "ø", "o",
	"ú", "u", "ù", "u", "û", "u", "ü", "u",
	"ñ", "n", "ç", "c", "ý", "y", "ÿ", "y", "ł", "l", "ß", "ss",
)

// foldName reduces a name to lowercase, accent-free words separated by single
// spaces, with punctuation and hyphens read as spaces.
func foldName(s string) string {
	folded := nameFolder.Replace(strings.ToLower(s))
	return strings.Join(strings.FieldsFunc(folded, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), " ")
}

// namedPeople returns the people a query names, at most maxNamedPeople, in
// search order. A full-name match wins outright. Without one, and only when a
// person outranked every title (peopleFirst), people whose names hold every
// word of the query count, so a surname alone still finds its people while a
// one-word title such as "Oppenheimer" keeps its film on top.
func namedPeople(query string, people []model.Person, peopleFirst bool) []model.Person {
	q := foldName(query)
	if q == "" {
		return nil
	}
	var exact, partial []model.Person
	words := strings.Fields(q)
	for _, p := range people {
		name := foldName(p.Name)
		if name == q {
			exact = append(exact, p)
			continue
		}
		nameWords := strings.Fields(name)
		if !slices.ContainsFunc(words, func(w string) bool { return !slices.Contains(nameWords, w) }) {
			partial = append(partial, p)
		}
	}
	if len(exact) == 0 && peopleFirst {
		exact = partial
	}
	return exact[:min(len(exact), maxNamedPeople)]
}

// offWork lists the TV genres whose credits are appearances, not a person's
// work.
var offWork = []string{"Talk", "News", "Reality"}

// isWork reports whether a credit is a film or show the person made, leaving
// out appearances as themselves and talk, news, and reality shows, whose huge
// vote counts would otherwise crowd out their films.
func isWork(c model.Credit) bool {
	if c.TMDBID == 0 || (c.Kind != "movie" && c.Kind != model.MediaTV) {
		return false
	}
	if c.Acting && strings.Contains(strings.ToLower(c.Character), "self") {
		return false
	}
	return c.Kind != model.MediaTV || !slices.ContainsFunc(c.Genres, func(g string) bool {
		return slices.Contains(offWork, g)
	})
}

// filmRow turns a person's credits into their row of films and shows: one card
// per title, best known first and then newest, capped at maxPersonFilms.
func filmRow(credits []model.Credit) ([]filmCard, bool) {
	type film struct {
		// credit is the first credit seen for the film.
		credit model.Credit
		// acting reports an acting credit on the film.
		acting bool
		// job is the first crew job on the film.
		job string
		// directed reports a directing credit on the film.
		directed bool
	}
	byID := make(map[string]*film)
	var order []*film
	for _, c := range credits {
		if !isWork(c) {
			continue
		}
		key := c.Kind + strconv.Itoa(c.TMDBID)
		f, ok := byID[key]
		if !ok {
			f = &film{credit: c}
			byID[key] = f
			order = append(order, f)
		}
		f.credit.Votes = max(f.credit.Votes, c.Votes)
		if f.credit.PosterURL == "" {
			f.credit.PosterURL = c.PosterURL
		}
		f.acting = f.acting || c.Acting
		if c.Crew && f.job == "" {
			f.job = c.Job
		}
		f.directed = f.directed || c.Crew && c.Job == "Director"
	}
	slices.SortStableFunc(order, func(a, b *film) int {
		return cmp.Or(cmp.Compare(b.credit.Votes, a.credit.Votes), cmp.Compare(b.credit.Year, a.credit.Year))
	})
	order = order[:min(len(order), maxPersonFilms)]
	var acts, directs bool
	cards := make([]filmCard, 0, len(order))
	for _, f := range order {
		role := f.job
		switch {
		case f.acting && f.directed:
			role = "Actor, director"
		case f.acting:
			role = "Actor"
		case f.directed:
			role = "Director"
		}
		acts = acts || f.acting
		directs = directs || f.directed
		cards = append(cards, filmCard{
			Path: f.credit.Path(), Title: f.credit.Title, Year: f.credit.Year,
			PosterURL: f.credit.PosterURL, Role: role,
		})
	}
	return cards, acts && directs
}

// attachPersonFilms gives each person the query names a row of their films,
// fetching their credits at once, and takes them out of the plain people
// shelf. A person whose credits fail to load stays on the people shelf.
// peopleFirst reports that a person outranked every title in the search.
func (s *Server) attachPersonFilms(ctx context.Context, query string, peopleFirst bool, data *pageData) {
	named := namedPeople(query, data.SearchPeople, peopleFirst)
	if len(named) == 0 {
		return
	}
	rows := make([]*personFilms, len(named))
	var wg sync.WaitGroup
	for i, p := range named {
		wg.Go(func() {
			person, err := s.tmdb.Person(ctx, p.TMDBID)
			if err != nil {
				s.log.Error("search person fetch failed", "id", p.TMDBID, "err", err)
				return
			}
			films, both := filmRow(person.Credits)
			if len(films) == 0 {
				return
			}
			rows[i] = &personFilms{Person: p, Films: films, DoesBoth: both}
		})
	}
	wg.Wait()
	shown := make(map[int]bool)
	for _, row := range rows {
		if row != nil {
			data.NamedPeople = append(data.NamedPeople, *row)
			shown[row.Person.TMDBID] = true
		}
	}
	if len(data.NamedPeople) == 0 {
		return
	}
	data.SearchPeople = slices.DeleteFunc(slices.Clone(data.SearchPeople), func(p model.Person) bool {
		return shown[p.TMDBID]
	})
	data.TitlesHeading = "Titles with “" + query + "”"
	if len(data.NamedPeople) == 1 {
		data.TitlesHeading = "Titles with " + data.NamedPeople[0].Person.Name
	}
}
