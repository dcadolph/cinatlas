package httpcache

import "errors"

// ErrNotStored reports a request the cache could not answer under StoredOnly.
var ErrNotStored = errors.New("httpcache: answer not stored")
