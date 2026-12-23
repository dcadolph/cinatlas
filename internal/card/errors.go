package card

import "errors"

var (
	// ErrAssets reports a font or land outline that does not read.
	ErrAssets = errors.New("card: assets")
	// ErrDraw reports a picture that could not be written.
	ErrDraw = errors.New("card: draw")
)
