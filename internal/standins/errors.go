package standins

import "errors"

// ErrParse reports stand-in data that does not decode or does not hold
// together.
var ErrParse = errors.New("standins: parse")
