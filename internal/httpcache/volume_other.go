//go:build !unix

package httpcache

import (
	"errors"
	"os"
)

// statVolume reports that this platform cannot measure a filesystem, so the
// sweep keeps to its byte cap alone.
func statVolume(string) (volume, error) {
	return volume{}, errors.ErrUnsupported
}

// diskSize returns the file's length, the closest this platform reports to
// the space it takes on disk.
func diskSize(info os.FileInfo) int64 {
	return info.Size()
}
