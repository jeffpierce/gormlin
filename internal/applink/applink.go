// Package applink asks the operating system which application opens a URL
// scheme, and hands a URL to that application.
package applink

import (
	"fmt"
	"regexp"
	"strings"
)

// MaxURLBytes bounds a URL handed to the operating system.
const MaxURLBytes = 8192

var schemePattern = regexp.MustCompile(`^[a-z][a-z0-9+.-]{1,62}$`)

// Scheme returns the lower-case scheme of rawURL and true when rawURL starts
// with a valid scheme followed by ':'. A valid scheme matches
// ^[a-z][a-z0-9+.-]{1,62}$ after lower-casing (2 to 63 characters: a
// one-letter scheme is a Windows drive letter, never a link).
func Scheme(rawURL string) (string, bool) {
	i := strings.IndexByte(rawURL, ':')
	if i < 0 {
		return "", false
	}
	scheme := strings.ToLower(rawURL[:i])
	if !schemePattern.MatchString(scheme) {
		return "", false
	}
	return scheme, true
}

// Handler returns the display name of the application the operating system
// has registered for scheme. found is false, with a nil error, when no
// application is registered. err is non-nil when scheme is not valid (same
// pattern as Scheme) or the operating system could not be asked.
func Handler(scheme string) (app string, found bool, err error) {
	lower := strings.ToLower(scheme)
	if !schemePattern.MatchString(lower) {
		return "", false, fmt.Errorf("applink: invalid scheme %q", scheme)
	}
	return handler(lower)
}

// Open hands rawURL to the application registered for its scheme. It returns
// an error when rawURL has no valid scheme, is longer than MaxURLBytes,
// contains a space or any byte below 0x20 or 0x7f, or the operating system
// refuses.
func Open(rawURL string) error {
	if _, ok := Scheme(rawURL); !ok {
		return fmt.Errorf("applink: URL has no valid scheme")
	}
	if len(rawURL) > MaxURLBytes {
		return fmt.Errorf("applink: URL is %d bytes, the limit is %d", len(rawURL), MaxURLBytes)
	}
	for i := 0; i < len(rawURL); i++ {
		b := rawURL[i]
		if b == ' ' || b < 0x20 || b == 0x7f {
			return fmt.Errorf("applink: URL contains byte 0x%02x at offset %d", b, i)
		}
	}
	return open(rawURL)
}
