package web

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// cardExt ends the file name of every stored picture.
	cardExt = ".png"
	// maxCardBytes caps the pictures kept on disk.
	maxCardBytes = 150 << 20
)

// cardFile is one stored picture.
type cardFile struct {
	// size is the file's size in bytes.
	size int64
	// written is when the picture was drawn.
	written time.Time
}

// cardStore keeps drawn pictures on disk, each named by what it says, and
// drops the oldest when they take too much room. It is safe for concurrent
// use.
type cardStore struct {
	// dir is the folder of pictures.
	dir string
	// limit caps the bytes kept.
	limit int64
	// mu guards files and total.
	mu sync.Mutex
	// files maps a picture's name to its file.
	files map[string]cardFile
	// total is the size of all files.
	total int64
}

// openCardStore returns the store in dir, making the folder when it is
// missing and removing pictures left half written.
func openCardStore(dir string, limit int64) (*cardStore, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("%w: make folder: %w", ErrCardStore, err)
	}
	dirents, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("%w: list folder: %w", ErrCardStore, err)
	}
	c := &cardStore{dir: dir, limit: limit, files: map[string]cardFile{}}
	for _, d := range dirents {
		if strings.HasPrefix(d.Name(), savedPageTmp) {
			_ = os.Remove(filepath.Join(dir, d.Name()))
			continue
		}
		name, isCard := strings.CutSuffix(d.Name(), cardExt)
		info, err := d.Info()
		if !isCard || err != nil {
			continue
		}
		c.files[name] = cardFile{size: info.Size(), written: info.ModTime()}
		c.total += info.Size()
	}
	return c, nil
}

// Get returns the picture with a name, and false when there is none.
func (c *cardStore) Get(name string) ([]byte, bool) {
	c.mu.Lock()
	_, ok := c.files[name]
	c.mu.Unlock()
	if !ok {
		return nil, false
	}
	raw, err := os.ReadFile(filepath.Join(c.dir, name+cardExt))
	return raw, err == nil
}

// Put stores a picture under a name, whole or not at all, then drops the
// oldest ones past the limit.
func (c *cardStore) Put(name string, raw []byte) error {
	tmp, err := os.CreateTemp(c.dir, savedPageTmp+"*")
	if err != nil {
		return fmt.Errorf("%w: %w", ErrCardStore, err)
	}
	_, err = tmp.Write(raw)
	if err = errors.Join(err, tmp.Close()); err == nil {
		err = os.Rename(tmp.Name(), filepath.Join(c.dir, name+cardExt))
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return fmt.Errorf("%w: %w", ErrCardStore, err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.total += int64(len(raw)) - c.files[name].size
	c.files[name] = cardFile{size: int64(len(raw)), written: time.Now()}
	c.trim(name)
	return nil
}

// trim drops the oldest pictures, but not the one named keep, until a tenth
// of the limit is free again. The caller holds mu.
func (c *cardStore) trim(keep string) {
	if c.total <= c.limit {
		return
	}
	names := make([]string, 0, len(c.files))
	for name := range c.files {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(c.files[a].written.Compare(c.files[b].written), cmp.Compare(a, b))
	})
	for _, name := range names {
		if c.total <= c.limit-c.limit/10 {
			return
		}
		if name == keep {
			continue
		}
		c.total -= c.files[name].size
		delete(c.files, name)
		_ = os.Remove(filepath.Join(c.dir, name+cardExt))
	}
}
