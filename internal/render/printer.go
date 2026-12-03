package render

import (
	"fmt"
	"io"
)

// printer writes formatted lines and keeps the first write error, so a view can
// write freely and report one failure at the end. Once a write fails, every
// later write is skipped.
type printer struct {
	w   io.Writer
	err error
}

// newPrinter returns a printer writing to w. It panics on a nil writer, which is
// a developer error.
func newPrinter(w io.Writer) *printer {
	if w == nil {
		panic("render: writer required")
	}
	return &printer{w: w}
}

// printf writes a formatted string unless an earlier write failed.
func (p *printer) printf(format string, a ...any) {
	if p.err != nil {
		return
	}
	if _, err := fmt.Fprintf(p.w, format, a...); err != nil {
		p.err = fmt.Errorf("%w: %w", ErrWrite, err)
	}
}

// println writes its operands and a newline unless an earlier write failed.
func (p *printer) println(a ...any) {
	if p.err != nil {
		return
	}
	if _, err := fmt.Fprintln(p.w, a...); err != nil {
		p.err = fmt.Errorf("%w: %w", ErrWrite, err)
	}
}
