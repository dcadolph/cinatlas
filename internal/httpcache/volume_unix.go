//go:build unix

package httpcache

import (
	"os"
	"syscall"
)

// statVolume reports the room left on the filesystem holding dir.
func statVolume(dir string) (volume, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return volume{}, err
	}
	bsize := uint64(st.Bsize) //nolint:gosec,unconvert // Bsize is signed on Linux and never negative.
	return volume{
		freeBytes: st.Bavail * bsize, totalBytes: st.Blocks * bsize,
		freeFiles: st.Ffree, totalFiles: st.Files,
	}, nil
}

// diskSize returns the space a file takes on disk, which for a small file is
// a whole block however few bytes it holds.
func diskSize(info os.FileInfo) int64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Blocks > 0 {
		return max(st.Blocks*512, info.Size())
	}
	return info.Size()
}
