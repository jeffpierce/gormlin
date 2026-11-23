package nativealert

import (
	"errors"
	"strings"
)

// ErrConfirmUnsupported means this platform has no native yes/no dialog wired
// here. The caller falls back to Show and tells the person what to do by hand.
var ErrConfirmUnsupported = errors.New("native confirm unsupported")

// Confirm presents one bounded native Yes/No question whose default button is
// No, and reports whether the person pressed Yes. It blocks until answered.
func Confirm(alert Alert) (bool, error) {
	title := strings.TrimSpace(alert.Title)
	body := bounded(alert.Body, maxBodyRunes)
	if title == "" || body == "" {
		return false, errors.New("native confirm requires a title and body")
	}
	return confirmNative(Alert{Title: title, Body: body})
}
