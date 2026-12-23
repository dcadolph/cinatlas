package gather

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

// journal is one stage's answers by key, kept in a file that only grows, so a
// stopped run loses at most the batch in hand.
type journal[T any] struct {
	// path is the file.
	path string
	// have maps a key to its answer.
	have map[string]T
}

// line is one entry of a journal's file.
type line[T any] struct {
	// Key names what the answer is about.
	Key string `json:"k"`
	// Value is the answer.
	Value T `json:"v"`
}

// openJournal reads the journal named name in dir, empty when there is none.
// A last line cut short by a stopped run is taken off the file.
func openJournal[T any](dir, name string) (*journal[T], error) {
	j := &journal[T]{path: filepath.Join(dir, name), have: map[string]T{}}
	raw, err := os.ReadFile(j.path)
	if os.IsNotExist(err) {
		return j, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrWork, err)
	}
	whole := bytes.LastIndexByte(raw, '\n') + 1
	if whole < len(raw) {
		if err := os.Truncate(j.path, int64(whole)); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrWork, err)
		}
	}
	for text := range bytes.Lines(raw[:whole]) {
		var l line[T]
		if err := json.Unmarshal(text, &l); err != nil {
			return nil, fmt.Errorf("%w: %s: %w", ErrWork, name, err)
		}
		j.have[l.Key] = l.Value
	}
	return j, nil
}

// lacks returns the keys the journal has no answer for, sorted, none twice.
func (j *journal[T]) lacks(keys []string) []string {
	need := slices.Clone(keys)
	slices.Sort(need)
	return slices.DeleteFunc(slices.Compact(need), func(key string) bool {
		_, ok := j.have[key]
		return ok
	})
}

// add saves a batch of answers.
func (j *journal[T]) add(batch map[string]T) error {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	for _, key := range slices.Sorted(maps.Keys(batch)) {
		if err := enc.Encode(line[T]{Key: key, Value: batch[key]}); err != nil {
			return fmt.Errorf("%w: encode: %w", ErrWork, err)
		}
	}
	f, err := os.OpenFile(j.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644) //nolint:gosec // Public data.
	if err != nil {
		return fmt.Errorf("%w: %w", ErrWork, err)
	}
	if _, err := f.Write(b.Bytes()); err != nil {
		_ = f.Close()
		return fmt.Errorf("%w: %w", ErrWork, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("%w: %w", ErrWork, err)
	}
	maps.Copy(j.have, batch)
	return nil
}
