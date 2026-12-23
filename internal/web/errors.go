package web

import "errors"

var (
	// ErrPageStore reports a saved page that could not be written or read.
	ErrPageStore = errors.New("web: page store")
	// ErrCardStore reports a link picture that could not be stored.
	ErrCardStore = errors.New("web: card store")
	// ErrPageBuild reports a page that could not be built whole.
	ErrPageBuild = errors.New("web: page build")
)
