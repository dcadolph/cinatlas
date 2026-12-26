package web

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata"

	"github.com/BurntSushi/toml"

	"github.com/dcadolph/cinatlas/internal/standins"
	"github.com/dcadolph/cinatlas/internal/standins/gather"
	"github.com/dcadolph/cinatlas/internal/wikidata"
)

//go:embed prompts.toml
var promptsTOML []byte

const (
	// promptSlots is how many prompts the home page shows, one per slot.
	promptSlots = 5
	// promptGapDays is how many days must pass before a slot shows the same
	// subject again.
	promptGapDays = 14
	// promptKeepDays is how many days of picks the history keeps.
	promptKeepDays = 30
	// promptZone is the time zone whose midnight turns the prompts over.
	promptZone = "America/Chicago"
)

// promptEntry is one subject a home prompt can ask about.
type promptEntry struct {
	// Name is the subject as the prompt shows it.
	Name string `toml:"name"`
	// Query is what the prompt's page searches for, Name when empty.
	Query string `toml:"q,omitempty"`
}

// query returns what the prompt's page searches for.
func (e promptEntry) query() string {
	if e.Query != "" {
		return e.Query
	}
	return e.Name
}

// barredSubjects are subjects no home prompt may ask about, in lower case:
// Russian cities, and a title whose stand-in is one.
var barredSubjects = []string{
	"moscow", "saint petersburg", "st. petersburg", "st petersburg", "leningrad", "volgograd", "stalingrad",
	"kaliningrad", "kazan", "novosibirsk", "yekaterinburg", "nizhny novgorod", "sochi", "vladivostok",
	"murmansk", "samara", "omsk", "rostov-on-don", "irkutsk", "yakutsk", "jack ryan: shadow recruit",
}

// barredSubject reports whether a prompt may not ask about e, by the name it
// shows or the page it opens. Words after a comma, such as a country, do not
// hide a city.
func barredSubject(e promptEntry) bool {
	return slices.ContainsFunc([]string{e.Name, e.Query}, func(subject string) bool {
		city, _, _ := strings.Cut(subject, ",")
		return slices.Contains(barredSubjects, strings.ToLower(strings.TrimSpace(city)))
	})
}

// promptPools holds the subjects each home prompt slot draws from, in the
// shape of prompts.toml.
type promptPools struct {
	// Place feeds "What was shot in <place>?".
	Place []promptEntry `toml:"place"`
	// StoodIn feeds "What has <city> pretended to be?".
	StoodIn []promptEntry `toml:"stood_in"`
	// PlayedBy feeds "Which cities have played <city>?".
	PlayedBy []promptEntry `toml:"played_by"`
	// Person feeds "Where <person>'s titles were filmed".
	Person []promptEntry `toml:"person"`
	// Title feeds "Where was <title> really filmed?".
	Title []promptEntry `toml:"title"`
	// WrongPairs lists titles and places known not to go together, which
	// the atlas leaves out wherever they come from.
	WrongPairs []wrongPair `toml:"wrong_pairs"`
	// ConfirmedPairs lists titles and places a source shows go together,
	// which the atlas keeps and may show unasked.
	ConfirmedPairs []confirmedPair `toml:"confirmed_pairs"`
	// HeldPairs lists titles and places nobody has settled yet, which their
	// pages keep and nothing shown unasked names.
	HeldPairs []heldPair `toml:"held_pairs"`
	// Includes lists, for a pin's place, the places beside it whose films
	// its page takes in.
	Includes []placeInclude `toml:"includes"`
	// ProvenStandIns lists the stand-ins read by hand, which count as proven
	// whatever the reader makes of the title's article.
	ProvenStandIns []provenStandIn `toml:"proven_standins"`
	// ExplicitExclude lists titles too explicit for the general pages that
	// the explicit rule misses.
	ExplicitExclude []explicitExclude `toml:"explicit_exclude"`
}

// explicitExclude is a title kept off the general pages by hand.
type explicitExclude struct {
	// Title is the title's IMDB id.
	Title string `toml:"title"`
	// Reason says in a line why the title is explicit.
	Reason string `toml:"reason"`
}

// placeInclude is a place whose page takes in the films of places beside it.
type placeInclude struct {
	// Place is the place's name as its page is searched.
	Place string `toml:"place"`
	// Items are the Wikidata item ids of the places it takes in.
	Items []string `toml:"items"`
	// Reason says in a line why the places belong on its page.
	Reason string `toml:"reason"`
}

// wrongPair is a title recorded as shot at a place it was not shot at.
type wrongPair struct {
	// Title is the title's IMDB id.
	Title string `toml:"title"`
	// Place is the place's Wikidata item id.
	Place string `toml:"place"`
	// Reason says in a line why the pair is wrong.
	Reason string `toml:"reason"`
}

// confirmedPair is a title a source shows was shot at a place.
type confirmedPair struct {
	// Title is the title's IMDB id.
	Title string `toml:"title"`
	// Place is the place's Wikidata item id.
	Place string `toml:"place"`
	// Reason says in a line what the article shows.
	Reason string `toml:"reason"`
	// Article links the Wikipedia article that shows it.
	Article string `toml:"article"`
}

// heldPair is a title recorded at a place nothing read so far backs.
type heldPair struct {
	// Title is the title's IMDB id.
	Title string `toml:"title"`
	// Place is the place's Wikidata item id.
	Place string `toml:"place"`
	// Reason says in a line what is in doubt.
	Reason string `toml:"reason"`
}

// provenStandIn is a title whose filming place played a place of its story,
// read by hand.
type provenStandIn struct {
	// Title is the title's IMDB id.
	Title string `toml:"title"`
	// Place is the filming place's Wikidata item id.
	Place string `toml:"place"`
	// Story is the Wikidata item id of the place it played.
	Story string `toml:"story"`
	// Reason says in a line what the article shows.
	Reason string `toml:"reason"`
	// Article links the Wikipedia article that shows it.
	Article string `toml:"article"`
	// Leads marks a pair that may sum the title up: a main setting, mostly
	// shot there.
	Leads bool `toml:"leads"`
	// StoryName is the name to show for the story place when the film sets it
	// in a made-up one, whose item stands for the real place around it.
	StoryName string `toml:"story_name"`
}

var (
	// imdbTitleID matches an IMDB title id.
	imdbTitleID = regexp.MustCompile(`^tt[0-9]+$`)
	// wikidataItemID matches a Wikidata item id.
	wikidataItemID = regexp.MustCompile(`^Q[0-9]+$`)
	// wikipediaArticle matches a link to a Wikipedia article in any language.
	wikipediaArticle = regexp.MustCompile(`^https://[a-z-]+\.wikipedia\.org/wiki/[^\s]+$`)
)

// WrongPairs returns the wrong pairs in the embedded prompts.toml, for the
// atlas to leave out. A file that does not parse yields none, and the build
// tests catch it.
func WrongPairs() []wikidata.WrongPair {
	pools, err := parsePromptPools(promptsTOML)
	if err != nil {
		return nil
	}
	out := make([]wikidata.WrongPair, 0, len(pools.WrongPairs))
	for _, p := range pools.WrongPairs {
		out = append(out, wikidata.WrongPair{IMDBID: p.Title, Place: p.Place})
	}
	return out
}

// HeldPairs returns the held pairs in the embedded prompts.toml, for the
// atlas to name nowhere unasked. A file that does not parse yields none, and
// the build tests catch it.
func HeldPairs() []wikidata.HeldPair {
	pools, err := parsePromptPools(promptsTOML)
	if err != nil {
		return nil
	}
	out := make([]wikidata.HeldPair, 0, len(pools.HeldPairs))
	for _, p := range pools.HeldPairs {
		out = append(out, wikidata.HeldPair{IMDBID: p.Title, Place: p.Place})
	}
	return out
}

// ConfirmedPairs returns the confirmed pairs in the embedded prompts.toml,
// for the atlas to keep. A file that does not parse yields none, and the
// build tests catch it.
func ConfirmedPairs() []wikidata.ConfirmedPair {
	pools, err := parsePromptPools(promptsTOML)
	if err != nil {
		return nil
	}
	out := make([]wikidata.ConfirmedPair, 0, len(pools.ConfirmedPairs))
	for _, p := range pools.ConfirmedPairs {
		out = append(out, wikidata.ConfirmedPair{IMDBID: p.Title, Place: p.Place})
	}
	return out
}

// ProvenStandIns returns the hand-read stand-ins in the embedded
// prompts.toml, for `cinatlas standins` to build in. A file that does not
// parse yields none, and the build tests catch it.
func ProvenStandIns() []gather.Hand {
	pools, err := parsePromptPools(promptsTOML)
	if err != nil {
		return nil
	}
	out := make([]gather.Hand, 0, len(pools.ProvenStandIns))
	for _, p := range pools.ProvenStandIns {
		out = append(out, gather.Hand{IMDBID: p.Title, Shot: p.Place, Story: p.Story, StoryName: p.StoryName,
			Article: p.Article, Leads: p.Leads})
	}
	return out
}

// PlaceIncludes returns, from the embedded prompts.toml, the items each
// listed place's page takes in, keyed by the place's name. A file that does
// not parse yields none, and the build tests catch it.
func PlaceIncludes() map[string][]string {
	pools, err := parsePromptPools(promptsTOML)
	if err != nil {
		return nil
	}
	out := make(map[string][]string, len(pools.Includes))
	for _, in := range pools.Includes {
		out[in.Place] = append(out[in.Place], in.Items...)
	}
	return out
}

// explicitTitles returns the IMDB ids of the titles kept off the general
// pages by hand.
func (p promptPools) explicitTitles() map[string]bool {
	out := make(map[string]bool, len(p.ExplicitExclude))
	for _, e := range p.ExplicitExclude {
		out[e.Title] = true
	}
	return out
}

// bySlot returns the pools in slot order.
func (p promptPools) bySlot() [promptSlots][]promptEntry {
	return [promptSlots][]promptEntry{p.Place, p.StoodIn, p.PlayedBy, p.Person, p.Title}
}

// parsePromptPools reads prompts.toml, refusing unknown keys, nameless
// entries, and barred subjects, so a hand edit with a typo fails the build instead of a slot.
func parsePromptPools(raw []byte) (promptPools, error) {
	var pools promptPools
	meta, err := toml.Decode(string(raw), &pools)
	if err != nil {
		return promptPools{}, fmt.Errorf("prompt pools parse failed: %w", err)
	}
	if undecoded := meta.Undecoded(); len(undecoded) > 0 {
		return promptPools{}, fmt.Errorf("prompt pools have unknown key %q", undecoded[0].String())
	}
	for slot, entries := range pools.bySlot() {
		for _, e := range entries {
			if e.Name == "" {
				return promptPools{}, fmt.Errorf("prompt pools: slot %s has an entry with no name",
					homePromptSlots[slot].Key)
			}
			if barredSubject(e) {
				return promptPools{}, fmt.Errorf("prompt pools: slot %s may not ask about %q",
					homePromptSlots[slot].Key, e.Name)
			}
		}
	}
	for _, p := range pools.WrongPairs {
		if !imdbTitleID.MatchString(p.Title) || !wikidataItemID.MatchString(p.Place) || p.Reason == "" {
			return promptPools{}, fmt.Errorf("prompt pools: wrong pair %+v needs an IMDB title, "+
				"a Wikidata place, and a reason", p)
		}
	}
	for _, p := range pools.HeldPairs {
		if !imdbTitleID.MatchString(p.Title) || !wikidataItemID.MatchString(p.Place) || p.Reason == "" {
			return promptPools{}, fmt.Errorf("prompt pools: held pair %+v needs an IMDB title, "+
				"a Wikidata place, and a reason", p)
		}
	}
	wrong := make(map[string]bool, len(pools.WrongPairs))
	for _, p := range pools.WrongPairs {
		wrong[p.Title+"|"+p.Place] = true
	}
	for _, p := range pools.ConfirmedPairs {
		if !imdbTitleID.MatchString(p.Title) || !wikidataItemID.MatchString(p.Place) || p.Reason == "" ||
			!wikipediaArticle.MatchString(p.Article) {
			return promptPools{}, fmt.Errorf("prompt pools: confirmed pair %+v needs an IMDB title, "+
				"a Wikidata place, a reason, and a Wikipedia article", p)
		}
		if wrong[p.Title+"|"+p.Place] {
			return promptPools{}, fmt.Errorf("prompt pools: pair %s at %s is both wrong and confirmed", p.Title, p.Place)
		}
	}
	for _, p := range pools.ProvenStandIns {
		if !imdbTitleID.MatchString(p.Title) || !wikidataItemID.MatchString(p.Place) ||
			!wikidataItemID.MatchString(p.Story) || p.Place == p.Story || p.Reason == "" ||
			!wikipediaArticle.MatchString(p.Article) {
			return promptPools{}, fmt.Errorf("prompt pools: proven stand-in %+v needs an IMDB title, "+
				"two Wikidata places, a reason, and a Wikipedia article", p)
		}
		if wrong[p.Title+"|"+p.Place] {
			return promptPools{}, fmt.Errorf("prompt pools: pair %s at %s is both wrong and a proven stand-in",
				p.Title, p.Place)
		}
	}
	for _, in := range pools.Includes {
		valid := strings.TrimSpace(in.Place) != "" && len(in.Items) > 0 && in.Reason != ""
		for _, item := range in.Items {
			valid = valid && wikidataItemID.MatchString(item)
		}
		if !valid {
			return promptPools{}, fmt.Errorf("prompt pools: include %+v needs a place, "+
				"Wikidata items, and a reason", in)
		}
	}
	for _, e := range pools.ExplicitExclude {
		if !imdbTitleID.MatchString(e.Title) || e.Reason == "" {
			return promptPools{}, fmt.Errorf("prompt pools: explicit exclude %+v needs an IMDB title and a reason", e)
		}
	}
	return pools, nil
}

// promptSlot is one line of the home prompts: its wording around the
// subject, the page it opens, and the subject it shows when nothing passes.
type promptSlot struct {
	// Key names the slot in prompts.toml and in logs.
	Key string
	// Before is the wording ahead of the subject.
	Before string
	// After is the wording behind the subject.
	After string
	// Path is the page the prompt opens, before its query.
	Path string
	// Suffix follows the query in the link, such as a reverse flag.
	Suffix string
	// Fixed is the slot's original subject, shown when no subject passes.
	Fixed promptEntry
	// Reverse reports that a stand-ins slot asks what played the place.
	Reverse bool
	// Spare is the place a stand-ins slot falls back to while it asks the
	// place question instead. It is empty on every other slot.
	Spare promptEntry
}

// homePromptSlots lists the slots in the order the home page shows them.
var homePromptSlots = [promptSlots]promptSlot{
	{Key: "place", Before: "What was shot in ", After: "?", Path: "/place",
		Fixed: promptEntry{Name: "Wadi Rum"}},
	{Key: "stood_in", Before: "What has ", After: " pretended to be?", Path: "/doubles",
		Fixed: promptEntry{Name: "Vancouver"}, Spare: promptEntry{Name: "Iceland"}},
	{Key: "played_by", Before: "Which cities have played ", After: "?", Path: "/doubles",
		Suffix: "&reverse=1", Fixed: promptEntry{Name: "New York", Query: "New York City"},
		Reverse: true, Spare: promptEntry{Name: "Dubrovnik"}},
	{Key: "person", Before: "Where ", After: "'s titles were filmed", Path: "/globe",
		Fixed: promptEntry{Name: "Bryan Cranston"}},
	{Key: "title", Before: "Where was ", After: " really filmed?", Path: "/movie",
		Fixed: promptEntry{Name: "Saving Private Ryan"}},
}

// homePrompt is one prompt as the home page renders it.
type homePrompt struct {
	// Before is the wording ahead of the subject.
	Before string
	// Subject is the place, person, or title, shown in bold.
	Subject string
	// After is the wording behind the subject.
	After string
	// URL opens the prompt's answer page.
	URL string
}

// render fills the slot's wording and link with one subject.
func (sl promptSlot) render(e promptEntry) homePrompt {
	return homePrompt{
		Before:  sl.Before,
		Subject: e.Name,
		After:   sl.After,
		URL:     sl.Path + "?q=" + url.QueryEscape(e.query()) + sl.Suffix,
	}
}

// provenSlots returns the slots and pools the board runs on. A stand-ins slot
// keeps only the places with enough proven pairs, and while fewer than
// floorStandInPool have them it asks the place question instead.
func provenSlots(pools [promptSlots][]promptEntry, stands *standins.Set) ([promptSlots]promptSlot,
	[promptSlots][]promptEntry) {
	slots := homePromptSlots
	for i, sl := range slots {
		if sl.Spare.Name == "" {
			continue
		}
		var proven []promptEntry
		for _, e := range pools[i] {
			if standInsMeetFloor(stands.Count(placeName(e.query()), sl.Reverse)) {
				proven = append(proven, e)
			}
		}
		if len(proven) < floorStandInPool {
			slots[i], pools[i] = homePromptSlots[0], pools[0]
			slots[i].Fixed = sl.Spare
			continue
		}
		pools[i] = proven
		if !slices.Contains(proven, sl.Fixed) {
			slots[i].Fixed = proven[0]
		}
	}
	return slots, pools
}

// fixedPrompts returns every slot's original prompt.
func fixedPrompts(slots [promptSlots]promptSlot) []homePrompt {
	out := make([]homePrompt, 0, promptSlots)
	for _, sl := range slots {
		out = append(out, sl.render(sl.Fixed))
	}
	return out
}

// promptBoard picks each day's home prompts and remembers past picks, so a
// day keeps its prompts across restarts and a slot never repeats a subject
// within promptGapDays.
type promptBoard struct {
	// slots are the questions the board asks, in page order.
	slots [promptSlots]promptSlot
	// pools are the subjects each slot draws from.
	pools [promptSlots][]promptEntry
	// zone is the time zone whose midnight turns the prompts over.
	zone *time.Location
	// log receives history write failures.
	log *slog.Logger
	// mu guards the fields below.
	mu sync.Mutex
	// file is where the history is saved, empty to keep it in memory only.
	file string
	// passed holds, per slot, the subjects whose pages met their minimum on
	// the latest check. It is nil until the first check finishes.
	passed *[promptSlots]map[string]bool
	// history maps each day to the subject name each slot showed.
	history map[string][promptSlots]string
}

// newPromptBoard returns a board asking slots about the subjects in pools,
// with an empty history.
func newPromptBoard(slots [promptSlots]promptSlot, pools [promptSlots][]promptEntry,
	log *slog.Logger) (*promptBoard, error) {
	zone, err := time.LoadLocation(promptZone)
	if err != nil {
		return nil, fmt.Errorf("prompt zone load failed: %w", err)
	}
	return &promptBoard{
		slots:   slots,
		pools:   pools,
		zone:    zone,
		log:     log,
		history: make(map[string][promptSlots]string),
	}, nil
}

// useFile loads the saved history from path, if any, and saves there from
// now on. A missing file starts an empty history.
func (b *promptBoard) useFile(path string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.file = path
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("prompt history read failed: %w", err)
	}
	var history map[string][promptSlots]string
	if err := json.Unmarshal(raw, &history); err != nil {
		return fmt.Errorf("prompt history parse failed: %w", err)
	}
	for day, names := range history {
		b.history[day] = names
	}
	return nil
}

// setPassed records the subjects that met their minimum on the latest check.
func (b *promptBoard) setPassed(passed [promptSlots]map[string]bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.passed = &passed
}

// day returns the prompt day now falls in.
func (b *promptBoard) day(now time.Time) string {
	return now.In(b.zone).Format(time.DateOnly)
}

// today returns the prompts for now's day. The first call on a day picks
// them and saves the pick, and later calls repeat it. Before the first check
// has finished nothing is picked, and every slot shows its original prompt.
func (b *promptBoard) today(now time.Time) []homePrompt {
	day := b.day(now)
	b.mu.Lock()
	defer b.mu.Unlock()
	names, ok := b.history[day]
	if !ok {
		if b.passed == nil {
			return fixedPrompts(b.slots)
		}
		names = b.pick(now)
		b.history[day] = names
		b.prune(now)
		if err := b.save(); err != nil {
			b.log.Error("prompt history save failed", "err", err)
		}
	}
	out := make([]homePrompt, 0, promptSlots)
	for slot, sl := range b.slots {
		entry := sl.Fixed
		for _, e := range b.pools[slot] {
			if e.Name == names[slot] {
				entry = e
				break
			}
		}
		out = append(out, sl.render(entry))
	}
	return out
}

// pick chooses now's subject for every slot from the subjects that passed
// the latest check and that no slot asking the same question has shown within
// promptGapDays. The
// order is a hash of the day, slot, and name, so a day's pick depends only
// on the date and what came before it. A slot with no such subject takes
// its original one. The caller holds mu.
func (b *promptBoard) pick(now time.Time) [promptSlots]string {
	day := b.day(now)
	var names [promptSlots]string
	for slot, sl := range b.slots {
		recent := make(map[string]bool)
		for d := 1; d < promptGapDays; d++ {
			if past, ok := b.history[b.day(now.AddDate(0, 0, -d))]; ok {
				for other, o := range b.slots {
					recent[past[other]] = recent[past[other]] || o.Key == sl.Key
				}
			}
		}
		for other := range slot {
			if b.slots[other].Key == sl.Key {
				recent[names[other]] = true
			}
		}
		names[slot] = sl.Fixed.Name
		var best uint64
		found := false
		for _, e := range b.pools[slot] {
			if !b.passed[slot][e.Name] || recent[e.Name] {
				continue
			}
			h := fnv.New64a()
			h.Write([]byte(day + "|" + strconv.Itoa(slot) + "|" + e.Name))
			if rank := h.Sum64(); !found || rank < best {
				best, found, names[slot] = rank, true, e.Name
			}
		}
	}
	return names
}

// prune drops days older than promptKeepDays. The caller holds mu.
func (b *promptBoard) prune(now time.Time) {
	oldest := b.day(now.AddDate(0, 0, -promptKeepDays))
	for day := range b.history {
		if day < oldest {
			delete(b.history, day)
		}
	}
}

// save writes the history to the board's file through a temporary file, so
// a crash never leaves half a history. The caller holds mu.
func (b *promptBoard) save() error {
	if b.file == "" {
		return nil
	}
	raw, err := json.Marshal(b.history)
	if err != nil {
		return fmt.Errorf("prompt history marshal failed: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(b.file), ".prompts-*")
	if err != nil {
		return fmt.Errorf("prompt history temp file failed: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("prompt history write failed: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("prompt history close failed: %w", err)
	}
	if err := os.Rename(tmp.Name(), b.file); err != nil {
		return fmt.Errorf("prompt history rename failed: %w", err)
	}
	return nil
}
