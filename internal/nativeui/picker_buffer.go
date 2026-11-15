package nativeui

import (
	"bytes"
	"errors"
)

// Bound even a malfunctioning child, without retaining native diagnostics that
// might include a selected path. Diagnostics are not forwarded to page content.
type pickerBuffer struct {
	bytes.Buffer
	limit int
}

func (b *pickerBuffer) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.Len() {
		return 0, errors.New("native picker output exceeded limit")
	}
	return b.Buffer.Write(p)
}
