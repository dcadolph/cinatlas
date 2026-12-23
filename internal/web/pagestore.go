package web

import (
	"cmp"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// savedPageExt ends the file name of every saved page.
	savedPageExt = ".html.gz"
	// savedPageTmp starts the file name of a page still being written.
	savedPageTmp = ".tmp-"
	// savedPageKeep is how long a saved page is served before it is dropped.
	savedPageKeep = 30 * 24 * time.Hour
	// savedPageBare marks a bare page in its gzip header.
	savedPageBare = "bare"
)

// savedPage is one page kept on disk.
type savedPage struct {
	// Path is the page's address.
	Path string
	// Key names what the page is about: a Wikidata item or an IMDB id. It
	// stays the same when the address changes.
	Key string
	// Built is when the page was built.
	Built time.Time
	// Bare reports a page saved without some of its pictures.
	Bare bool
}

// pageStore keeps whole pages on disk, one gzip file each. Each file's gzip
// header holds the page's facts, so the files are the only record and there is
// no index to fall out of step. It is safe for concurrent use.
type pageStore struct {
	// dir is the folder of pages.
	dir string
	// now returns the current time and is replaced in tests.
	now func() time.Time
	// mu guards byPath and byKey.
	mu sync.RWMutex
	// byPath finds pages by address.
	byPath map[string]savedPage
	// byKey finds the address of the page about a key.
	byKey map[string]string
}

// openPageStore returns the store in dir, making the folder when it is
// missing. A file that does not read as a page is removed, and so is one left
// half written.
func openPageStore(dir string) (*pageStore, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("%w: make folder: %w", ErrPageStore, err)
	}
	dirents, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("%w: list folder: %w", ErrPageStore, err)
	}
	p := &pageStore{dir: dir, now: time.Now, byPath: map[string]savedPage{}, byKey: map[string]string{}}
	for _, d := range dirents {
		file := filepath.Join(dir, d.Name())
		if strings.HasPrefix(d.Name(), savedPageTmp) {
			_ = os.Remove(file)
			continue
		}
		if !strings.HasSuffix(d.Name(), savedPageExt) {
			continue
		}
		page, err := readPageFacts(file)
		if err != nil || p.file(page.Path) != file {
			_ = os.Remove(file)
			continue
		}
		// Two addresses for one key means the page moved: the newer one stays.
		if old, ok := p.byPath[p.byKey[page.Key]]; ok {
			if old.Built.After(page.Built) {
				_ = os.Remove(file)
				continue
			}
			p.drop(old)
		}
		p.byPath[page.Path], p.byKey[page.Key] = page, page.Path
	}
	return p, nil
}

// readPageFacts reads the facts in a page file's gzip header.
func readPageFacts(file string) (savedPage, error) {
	f, err := os.Open(file)
	if err != nil {
		return savedPage{}, err
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return savedPage{}, err
	}
	return savedPage{Path: gz.Name, Key: gz.Comment, Built: gz.ModTime, Bare: string(gz.Extra) == savedPageBare}, nil
}

// file returns the file that holds the page at path.
func (p *pageStore) file(path string) string {
	sum := sha256.Sum256([]byte(path))
	return filepath.Join(p.dir, hex.EncodeToString(sum[:16])+savedPageExt)
}

// drop forgets page and removes its file. The caller holds mu, or is the
// only one with the store.
func (p *pageStore) drop(page savedPage) {
	delete(p.byPath, page.Path)
	if p.byKey[page.Key] == page.Path {
		delete(p.byKey, page.Key)
	}
	_ = os.Remove(p.file(page.Path))
}

// Get returns the saved page at path, and false when there is none.
func (p *pageStore) Get(path string) ([]byte, bool) {
	p.mu.RLock()
	page, ok := p.byPath[path]
	p.mu.RUnlock()
	if !ok || p.now().Sub(page.Built) > savedPageKeep {
		return nil, false
	}
	f, err := os.Open(p.file(path))
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, false
	}
	body, err := io.ReadAll(gz)
	if err != nil {
		return nil, false
	}
	return body, true
}

// Find returns the saved page about key, and false when there is none.
func (p *pageStore) Find(key string) (savedPage, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	page, ok := p.byPath[p.byKey[key]]
	return page, ok
}

// Put saves body as the page at path about key, in place of any page about
// key at another address. Bare says that some of its pictures are missing.
func (p *pageStore) Put(path, key string, body []byte, bare bool) error {
	page := savedPage{Path: path, Key: key, Built: p.now().Truncate(time.Second), Bare: bare}
	if err := p.write(page, body); err != nil {
		return fmt.Errorf("%w: write %s: %w", ErrPageStore, path, err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if old, ok := p.byPath[p.byKey[key]]; ok && old.Path != path {
		p.drop(old)
	}
	p.byPath[path], p.byKey[key] = page, path
	return nil
}

// write puts a page's file in place whole, or not at all.
func (p *pageStore) write(page savedPage, body []byte) error {
	tmp, err := os.CreateTemp(p.dir, savedPageTmp+"*")
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(tmp)
	gz.Name, gz.Comment, gz.ModTime = page.Path, page.Key, page.Built
	if page.Bare {
		gz.Extra = []byte(savedPageBare)
	}
	_, err = gz.Write(body)
	err = errors.Join(err, gz.Close(), tmp.Close())
	if err == nil {
		err = os.Rename(tmp.Name(), p.file(page.Path))
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

// Remove drops the page about key, if there is one.
func (p *pageStore) Remove(key string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if page, ok := p.byPath[p.byKey[key]]; ok {
		p.drop(page)
	}
}

// Expire drops every page older than savedPageKeep and returns how many.
func (p *pageStore) Expire() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	dropped := 0
	for _, page := range p.byPath {
		if p.now().Sub(page.Built) > savedPageKeep {
			p.drop(page)
			dropped++
		}
	}
	return dropped
}

// All returns every page that is still served, ordered by address.
func (p *pageStore) All() []savedPage {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make([]savedPage, 0, len(p.byPath))
	for _, page := range p.byPath {
		if p.now().Sub(page.Built) <= savedPageKeep {
			out = append(out, page)
		}
	}
	slices.SortFunc(out, func(a, b savedPage) int { return cmp.Compare(a.Path, b.Path) })
	return out
}
