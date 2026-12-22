package gather

import "errors"

// ErrWork reports a work file that is missing something or cannot be read.
var ErrWork = errors.New("gather: work file")
