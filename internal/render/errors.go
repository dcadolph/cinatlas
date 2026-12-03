package render

import "errors"

// ErrWrite reports output that could not be written.
var ErrWrite = errors.New("render write failed")
