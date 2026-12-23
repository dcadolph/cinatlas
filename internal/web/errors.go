package web

import "errors"

var (
	// ErrPageStore reports a saved page that could not be written or read.
	ErrPageStore = errors.New("web: page store")
	// ErrPageBuild reports a page that could not be built whole.
	ErrPageBuild = errors.New("web: page build")
)
