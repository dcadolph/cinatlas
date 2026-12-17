package httpcache

// volume reports how much room a filesystem has, in bytes and in file slots.
type volume struct {
	// freeBytes is the space an ordinary writer can still use.
	freeBytes uint64
	// totalBytes is the filesystem's size.
	totalBytes uint64
	// freeFiles is the number of file slots left.
	freeFiles uint64
	// totalFiles is the filesystem's file slot count.
	totalFiles uint64
}

// shortfall returns how many bytes and file slots must be freed for the
// volume to keep the given fraction of each free. Zero means none.
func (v volume) shortfall(fraction float64) (bytes, files int64) {
	return short(v.freeBytes, v.totalBytes, fraction), short(v.freeFiles, v.totalFiles, fraction)
}

// short returns how far free falls below fraction of total, or zero.
func short(free, total uint64, fraction float64) int64 {
	want := uint64(float64(total) * fraction)
	if free >= want {
		return 0
	}
	return int64(want - free)
}
