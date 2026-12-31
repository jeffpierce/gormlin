package message

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// Limits central-directory I/O before archive/zip can allocate an unbounded index.
type zipMetadataReader struct {
	ctx       context.Context
	src       io.ReaderAt
	remaining int64
	exhausted bool
}

func (r *zipMetadataReader) ReadAt(p []byte, off int64) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if int64(len(p)) > r.remaining {
		r.exhausted = true
		return 0, errors.New("ZIP preview read limit reached")
	}
	n, err := r.src.ReadAt(p, off)
	r.remaining -= int64(n)
	return n, err
}

type zipContextReader struct {
	ctx context.Context
	src io.Reader
}

func (r *zipContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.src.Read(p)
}

// zipPreviewClamp shortens a cause to a bounded, valid UTF-8 string. A reader's
// error text is not trusted to be well-formed, so it is sanitized first.
func zipPreviewClamp(s string, max int) string {
	s = strings.ToValidUTF8(s, "?")
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "..."
}

// zipPreviewNotes collects the limits that were hit, once each and bounded, so the
// closing lines stay small.
type zipPreviewNotes struct {
	items []string
}

func (n *zipPreviewNotes) add(note string) {
	if len(n.items) >= zipPreviewMaxNotes {
		return
	}
	for _, have := range n.items {
		if have == note {
			return
		}
	}
	n.items = append(n.items, note)
}

// zipPreviewBuffer appends only what fits its byte limit, never past zipPreviewMaxRendered.
type zipPreviewBuffer struct {
	b     strings.Builder
	limit int
}

func (w *zipPreviewBuffer) write(s string) bool {
	if s == "" {
		return true
	}
	if w.b.Len()+len(s) > w.limit {
		return false
	}
	w.b.WriteString(s)
	return true
}

func (w *zipPreviewBuffer) writef(format string, args ...any) bool {
	return w.write(fmt.Sprintf(format, args...))
}

func (w *zipPreviewBuffer) String() string { return w.b.String() }
