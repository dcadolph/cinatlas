package shotin

import "errors"

// ErrParse reports shot-in data that does not decode or does not hold
// together.
var ErrParse = errors.New("shotin: parse")
