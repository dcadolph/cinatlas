package wikibulk

import "errors"

// ErrRequest reports a request a source refused for good.
var ErrRequest = errors.New("wikibulk: request failed")

// ErrStopped reports a refusal that asking again will not change.
var ErrStopped = errors.New("not worth asking again")

// ErrWrite reports a file that could not be written.
var ErrWrite = errors.New("wikibulk: write failed")
