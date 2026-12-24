package web

import (
	_ "embed"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/dcadolph/cinatlas/internal/fold"
)

// peopleTSV lists the people whose pages have an address of their own: TMDB
// number and name, those with the most famous titles first. Someone on it
// stays on it, so an address does not come and go.
//
//go:embed people.tsv
var peopleTSV string

// firstPeople is how many of the listed people the People page links to.
const firstPeople = 100

// listedPerson is one person whose page has an address of its own.
type listedPerson struct {
	// ID is the TMDB number.
	ID int
	// Name is the name the address is made from.
	Name string
}

// path returns the address of the person's page.
func (p listedPerson) path() string {
	path := "/people/" + strconv.Itoa(p.ID)
	if slug := fold.Slug(p.Name); slug != "" {
		path += "-" + slug
	}
	return path
}

// key names the person's saved page.
func (p listedPerson) key() string { return "person/" + strconv.Itoa(p.ID) }

// rankedPeople returns the embedded list in its order. It panics on a
// malformed line, which only an edit to the file can cause.
var rankedPeople = sync.OnceValue(func() []listedPerson {
	var out []listedPerson
	for line := range strings.Lines(peopleTSV) {
		number, name, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		id, err := strconv.Atoi(number)
		if err != nil || id <= 0 || name == "" {
			panic(fmt.Sprintf("web: malformed listed person %q", line))
		}
		out = append(out, listedPerson{ID: id, Name: name})
	}
	return out
})

// listedPeople returns the embedded list by TMDB number.
var listedPeople = sync.OnceValue(func() map[int]listedPerson {
	out := map[int]listedPerson{}
	for _, p := range rankedPeople() {
		out[p.ID] = p
	}
	return out
})

// personPath returns the address of a person's page. Every link to one uses it.
func personPath(id int) string {
	if p, ok := listedPeople()[id]; ok {
		return p.path()
	}
	return "/person?id=" + strconv.Itoa(id)
}

// personURL links a person's page with the given parameters, leaving out empty and
// zero values so links stay short.
func personURL(id int, params url.Values) string {
	q := url.Values{}
	for key, vals := range params {
		if len(vals) > 0 && vals[0] != "" && vals[0] != "0" {
			q.Set(key, vals[0])
		}
	}
	path, query, _ := strings.Cut(personPath(id), "?")
	if query != "" {
		q.Set("id", strconv.Itoa(id))
	}
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

// personParams are the parameters a person's page carries to its new address.
func personParams(r *http.Request) url.Values {
	q, out := r.URL.Query(), url.Values{}
	for _, name := range []string{"sort", "decade", "media", "role", "genre", "placed", "page"} {
		out.Set(name, q.Get(name))
	}
	return out
}

// handlePersonAddress answers the address of a listed person's page. A wrong
// or old name in it leads to the right one.
func (s *Server) handlePersonAddress(w http.ResponseWriter, r *http.Request) {
	number, _, _ := strings.Cut(r.PathValue("person"), "-")
	id, err := strconv.Atoi(number)
	person, listed := listedPeople()[id]
	if err != nil || !listed {
		s.handleNotFound(w, r)
		return
	}
	if person.path() != r.URL.Path {
		w.Header().Set("Cache-Control", staticMaxAge)
		http.Redirect(w, r, personURL(id, personParams(r)), http.StatusMovedPermanently)
		return
	}
	s.renderPerson(w, r, id, pageData{})
}
