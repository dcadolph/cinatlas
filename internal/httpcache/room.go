package httpcache

import "fmt"

// unswept is the entry count before the first sweep has made one.
const unswept = -1

// Room is what the cache's volume holds and has left.
type Room struct {
	// Slots is how many files the volume can hold.
	Slots uint64
	// FreeSlots is how many more files it can take.
	FreeSlots uint64
	// Bytes is the volume's size.
	Bytes uint64
	// FreeBytes is the space an ordinary writer can still use.
	FreeBytes uint64
	// Answers is how many entries the last sweep left, negative before the
	// first one.
	Answers int64
}

// Short reports whether less than fraction of the file slots are free. A
// volume that counts no slots is never short of them.
func (r Room) Short(fraction float64) bool {
	return short(r.FreeSlots, r.Slots, fraction) > 0
}

// Room measures the volume holding the cache. The entries were counted by the
// last sweep, so asking never lists the cache.
func (t *Transport) Room() (Room, error) {
	v, err := t.statVolume(t.dir)
	if err != nil {
		return Room{}, fmt.Errorf("httpcache: measure volume: %w", err)
	}
	return Room{Slots: v.totalFiles, FreeSlots: v.freeFiles, Bytes: v.totalBytes, FreeBytes: v.freeBytes,
		Answers: t.answers.Load()}, nil
}
