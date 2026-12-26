package web

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/dcadolph/cinatlas/internal/model"
	"github.com/dcadolph/cinatlas/internal/tmdb"
)

// Target pool sizes for the slots drawn from ranked candidates. The place
// slot keeps every home globe place that passes.
const (
	// buildDoublesPool is how many cities each stand-ins slot keeps.
	buildDoublesPool = 25
	// buildPersonPool is how many people the person slot keeps.
	buildPersonPool = 40
	// buildTitlePool is how many titles the title slot keeps.
	buildTitlePool = 40
	// buildFilmPages is how many pages of the most-voted films feed the person
	// and title slots, twenty films a page.
	buildFilmPages = 20
	// buildCastDepth is how many top-billed cast members of each film count
	// toward the person ranking.
	buildCastDepth = 5
	// buildPersonTries caps how many ranked people are checked before the
	// person slot settles for fewer than its target.
	buildPersonTries = 100
)

// buildNotCities are home globe places that are not cities, left out of the
// stand-ins slots, whose wording says city.
var buildNotCities = []string{
	"Iceland", "Isle of Skye", "Lake Como", "Monument Valley", "Iguazu Falls", "Salar de Uyuni",
	"Masai Mara", "Palawan", "Bali", "Wadi Rum", "Fiji", "Kauai", "Svalbard", "Antarctica",
}

// buildDisplay renames a place query for display in a prompt.
var buildDisplay = map[string]string{"New York City": "New York"}

// BuildPromptPools fills every prompt slot from live data, keeping only
// subjects whose pages meet their slot's minimum, and returns the pools as
// prompts.toml text with each pool's size. Every slot's original subject is
// kept whatever its check says. Progress goes to progress, one line a
// subject.
func (s *Server) BuildPromptPools(ctx context.Context, progress func(string)) ([]byte, map[string]int, error) {
	var pools promptPools
	var err error
	if pools.Place, err = s.buildPlaces(ctx, progress); err != nil {
		return nil, nil, err
	}
	if pools.StoodIn, err = s.buildDoubles(ctx, 1, progress); err != nil {
		return nil, nil, err
	}
	if pools.PlayedBy, err = s.buildDoubles(ctx, 2, progress); err != nil {
		return nil, nil, err
	}
	films, err := s.buildFilms(ctx)
	if err != nil {
		return nil, nil, err
	}
	if pools.Person, err = s.buildPeople(ctx, films, progress); err != nil {
		return nil, nil, err
	}
	if pools.Title, err = s.buildTitles(ctx, films, progress); err != nil {
		return nil, nil, err
	}
	if current, err := parsePromptPools(promptsTOML); err == nil {
		pools = keepHandLists(pools, current)
	}
	raw := encodePromptPools(pools)
	if _, err := parsePromptPools(raw); err != nil {
		return nil, nil, fmt.Errorf("built pools do not parse: %w", err)
	}
	sizes := make(map[string]int, promptSlots)
	for slot, entries := range pools.bySlot() {
		sizes[homePromptSlots[slot].Key] = len(entries)
	}
	return raw, sizes, nil
}

// buildCheck checks one candidate and reports it to progress. A failed check
// leaves the candidate out, as a subject that sits out would be.
func (s *Server) buildCheck(ctx context.Context, slot int, e promptEntry, progress func(string)) promptVerdict {
	key := homePromptSlots[slot].Key
	verdict, err := s.checkPromptPatiently(ctx, key, e, promptBusyWait)
	switch {
	case err != nil:
		progress(fmt.Sprintf("%s %s: check failed: %v", key, e.Name, err))
	case verdict.Pass:
		progress(fmt.Sprintf("%s %s: kept, %s", key, e.Name, verdict.Detail))
	default:
		progress(fmt.Sprintf("%s %s: left out, %s", key, e.Name, verdict.Detail))
	}
	return verdict
}

// buildPlaces keeps the home globe places whose place pages pass.
func (s *Server) buildPlaces(ctx context.Context, progress func(string)) ([]promptEntry, error) {
	var kept []promptEntry
	for _, spot := range homePool() {
		if barredSubject(promptEntry{Name: spot.Name}) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		e := promptEntry{Name: spot.Name}
		if s.buildCheck(ctx, 0, e, progress).Pass {
			kept = append(kept, e)
		}
	}
	return withFixed(kept, 0), nil
}

// buildDoubles ranks the home globe cities by how many proven pairs
// their stand-ins page shows in the slot's direction and keeps the best that pass.
func (s *Server) buildDoubles(ctx context.Context, slot int, progress func(string)) ([]promptEntry, error) {
	type scored struct {
		// entry is the candidate city.
		entry promptEntry
		// pairs is how many proven pairs its page shows.
		pairs int
	}
	var passed []scored
	for _, spot := range homePool() {
		if barredSubject(promptEntry{Name: spot.Name}) || slices.Contains(buildNotCities, spot.Name) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		e := promptEntry{Name: spot.Name}
		if display, ok := buildDisplay[spot.Name]; ok {
			e = promptEntry{Name: display, Query: spot.Name}
		}
		verdict := s.buildCheck(ctx, slot, e, progress)
		if verdict.Pass {
			passed = append(passed, scored{entry: e, pairs: verdict.Score})
		}
	}
	sort.SliceStable(passed, func(i, j int) bool { return passed[i].pairs > passed[j].pairs })
	kept := make([]promptEntry, 0, buildDoublesPool)
	for _, p := range passed[:min(len(passed), buildDoublesPool)] {
		kept = append(kept, p.entry)
	}
	return withFixed(kept, slot), nil
}

// buildFilms returns the most-voted films, most votes first. Adult titles
// are never among them.
func (s *Server) buildFilms(ctx context.Context) ([]model.Movie, error) {
	var films []model.Movie
	for page := 1; page <= buildFilmPages; page++ {
		got, err := s.tmdb.Discover(ctx, tmdb.DiscoverQuery{SortBy: "vote_count.desc", Page: page})
		if err != nil {
			return nil, fmt.Errorf("most-voted films page %d failed: %w", page, err)
		}
		films = append(films, got...)
	}
	return films, nil
}

// buildPeople ranks the top-billed actors and the directors of the
// most-voted films, weighting each credit by how high its film ranks, and
// keeps the best that pass.
func (s *Server) buildPeople(ctx context.Context, films []model.Movie, progress func(string)) ([]promptEntry, error) {
	score := make(map[string]int)
	for rank, film := range films {
		movie, err := s.tmdb.Movie(ctx, film.TMDBID)
		if err != nil {
			progress(fmt.Sprintf("person ranking skips %s: %v", film.Title, err))
			continue
		}
		weight := len(films) - rank
		for _, p := range movie.Cast[:min(len(movie.Cast), buildCastDepth)] {
			score[p.Name] += weight
		}
		for _, name := range movie.DirectorNames() {
			score[name] += weight
		}
	}
	names := make([]string, 0, len(score))
	for name := range score {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if score[names[i]] != score[names[j]] {
			return score[names[i]] > score[names[j]]
		}
		return names[i] < names[j]
	})
	var kept []promptEntry
	for _, name := range names[:min(len(names), buildPersonTries)] {
		if len(kept) == buildPersonPool {
			break
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		e := promptEntry{Name: name}
		if s.buildCheck(ctx, 3, e, progress).Pass {
			kept = append(kept, e)
		}
	}
	return withFixed(kept, 3), nil
}

// buildTitles keeps the most-voted films whose pages pass, in vote order.
// A film whose title search would land on a different film is left out, so
// the prompt never opens the wrong page.
func (s *Server) buildTitles(ctx context.Context, films []model.Movie, progress func(string)) ([]promptEntry, error) {
	var kept []promptEntry
	seen := make(map[string]bool)
	for _, film := range films {
		if len(kept) == buildTitlePool {
			break
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if seen[film.Title] {
			continue
		}
		seen[film.Title] = true
		if barredSubject(promptEntry{Name: film.Title}) {
			continue
		}
		results, err := s.tmdb.SearchMovie(ctx, film.Title)
		if err != nil || len(results) == 0 || results[0].TMDBID != film.TMDBID {
			progress(fmt.Sprintf("title %s: left out, search opens another film", film.Title))
			continue
		}
		e := promptEntry{Name: film.Title}
		if s.buildCheck(ctx, 4, e, progress).Pass {
			kept = append(kept, e)
		}
	}
	return withFixed(kept, 4), nil
}

// withFixed returns entries with the slot's original subject added at the
// front when it is missing.
func withFixed(entries []promptEntry, slot int) []promptEntry {
	fixed := homePromptSlots[slot].Fixed
	for _, e := range entries {
		if e.Name == fixed.Name {
			return entries
		}
	}
	return append([]promptEntry{fixed}, entries...)
}

// keepHandLists returns pools with the lists kept by hand taken from
// current: the wrong pairs, the confirmed pairs, the held pairs, the
// includes, the proven stand-ins, and the explicit excludes.
func keepHandLists(pools, current promptPools) promptPools {
	pools.WrongPairs = current.WrongPairs
	pools.ConfirmedPairs = current.ConfirmedPairs
	pools.HeldPairs = current.HeldPairs
	pools.Includes = current.Includes
	pools.ProvenStandIns = current.ProvenStandIns
	pools.ExplicitExclude = current.ExplicitExclude
	return pools
}

// encodePromptPools writes pools as prompts.toml text, one inline entry a
// line so the file reads and edits as a list.
func encodePromptPools(pools promptPools) []byte {
	var b bytes.Buffer
	b.WriteString("# Home page prompt pools, one list per slot, in the order the home page shows them.\n")
	b.WriteString("# Built by `cinatlas prompts` from live data. Add or remove lines by hand freely.\n")
	b.WriteString("# A subject shows only on days its page meets its slot's minimum on the nightly check.\n")
	b.WriteString("# name is what the prompt shows. q, when set, is what the page searches for instead.\n")
	for slot, entries := range pools.bySlot() {
		fmt.Fprintf(&b, "\n%s = [\n", homePromptSlots[slot].Key)
		for _, e := range entries {
			if e.Query != "" {
				fmt.Fprintf(&b, "  { name = %s, q = %s },\n", tomlString(e.Name), tomlString(e.Query))
				continue
			}
			fmt.Fprintf(&b, "  { name = %s },\n", tomlString(e.Name))
		}
		b.WriteString("]\n")
	}
	b.WriteString("\n# Titles recorded as shot at a place they were not. The atlas leaves each title's\n")
	b.WriteString("# filming places at or within the place out of every page. title is the IMDB id,\n")
	b.WriteString("# place the Wikidata item id. Kept by hand: `cinatlas prompts` carries it over.\n")
	b.WriteString("wrong_pairs = [\n")
	for _, p := range pools.WrongPairs {
		fmt.Fprintf(&b, "  { title = %s, place = %s, reason = %s },\n",
			tomlString(p.Title), tomlString(p.Place), tomlString(p.Reason))
	}
	b.WriteString("]\n")
	b.WriteString("\n# Titles recorded at a place that nothing read so far backs. This is no verdict: their\n")
	b.WriteString("# pages keep the place, and nothing shown unasked names the title for it until someone\n")
	b.WriteString("# settles the pair. Kept by hand: `cinatlas prompts` carries it over.\n")
	b.WriteString("held_pairs = [\n")
	for _, p := range pools.HeldPairs {
		fmt.Fprintf(&b, "  { title = %s, place = %s, reason = %s },\n",
			tomlString(p.Title), tomlString(p.Place), tomlString(p.Reason))
	}
	b.WriteString("]\n")
	b.WriteString("\n# Titles a source shows were shot at a place the drop check doubts. The atlas keeps\n")
	b.WriteString("# each title's filming places at or within the place and may show them unasked.\n")
	b.WriteString("# article links the Wikipedia article that shows it. Kept by hand: `cinatlas prompts`\n")
	b.WriteString("# carries it over.\n")
	b.WriteString("confirmed_pairs = [\n")
	for _, p := range pools.ConfirmedPairs {
		fmt.Fprintf(&b, "  { title = %s, place = %s, reason = %s, article = %s },\n",
			tomlString(p.Title), tomlString(p.Place), tomlString(p.Reason), tomlString(p.Article))
	}
	b.WriteString("]\n")
	b.WriteString("\n# Places beside a pin whose films its page takes in, when a pin's films are filed\n")
	b.WriteString("# under them. place is the name the page searches, items the Wikidata item ids.\n")
	b.WriteString("# A country never belongs here. Kept by hand: `cinatlas prompts` carries it over.\n")
	b.WriteString("includes = [\n")
	for _, in := range pools.Includes {
		items := make([]string, len(in.Items))
		for i, item := range in.Items {
			items[i] = tomlString(item)
		}
		fmt.Fprintf(&b, "  { place = %s, items = [%s], reason = %s },\n",
			tomlString(in.Place), strings.Join(items, ", "), tomlString(in.Reason))
	}
	b.WriteString("]\n")
	b.WriteString("\n# Stand-ins, each read by hand in its title's article. The site shows these and no\n")
	b.WriteString("# others. title is the IMDB id, place the Wikidata item id where the camera was, story\n")
	b.WriteString("# the item id of the place it played. `cinatlas standins` builds them in and lists new\n")
	b.WriteString("# pairs to read in review.tsv. Read and turned down: Killers (Georgia did not play Nice,\n")
	b.WriteString("# Villefranche-sur-Mer did), Deutschland 83 (East Berlin was in East Germany), and Love\n")
	b.WriteString("# Happens (shot in Seattle too). Kept by hand: `cinatlas prompts` carries it over.\n")
	b.WriteString("# leads marks a pair that may sum the title up on its page, link picture, and Share\n")
	b.WriteString("# text: the story place is a main setting, mostly shot at the filming place. Leave it\n")
	b.WriteString("# out when unsure, and for one building or one scene. story_name is shown for a\n")
	b.WriteString("# made-up place, whose story item is the real place around it.\n")
	b.WriteString("proven_standins = [\n")
	for _, p := range pools.ProvenStandIns {
		extra := ""
		if p.Leads {
			extra = ", leads = true"
		}
		if p.StoryName != "" {
			extra += ", story_name = " + tomlString(p.StoryName)
		}
		fmt.Fprintf(&b, "  { title = %s, place = %s, story = %s, reason = %s, article = %s%s },\n", tomlString(p.Title),
			tomlString(p.Place), tomlString(p.Story), tomlString(p.Reason), tomlString(p.Article), extra)
	}
	b.WriteString("]\n")
	b.WriteString("\n# Titles too explicit for the general pages that the explicit rule misses. title is\n")
	b.WriteString("# the IMDB id. Kept by hand: `cinatlas prompts` carries it over.\n")
	b.WriteString("explicit_exclude = [\n")
	for _, e := range pools.ExplicitExclude {
		fmt.Fprintf(&b, "  { title = %s, reason = %s },\n", tomlString(e.Title), tomlString(e.Reason))
	}
	b.WriteString("]\n")
	return b.Bytes()
}

// tomlString quotes s as a TOML basic string.
func tomlString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}
