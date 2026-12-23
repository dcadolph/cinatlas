package gather

import "errors"

// ErrWork reports a work file that cannot be read or written.
var ErrWork = errors.New("gather: work file")
