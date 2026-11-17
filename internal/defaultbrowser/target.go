// Package defaultbrowser is Gormlin's standing as the operating system's web
// browser: registering with the OS so it is offered, reading whether it is the
// default, asking the OS to make it the default, and judging the targets the OS
// hands over once it is.
package defaultbrowser

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Refusal causes are the receipt vocabulary for a target Gormlin will not open.
const (
	CauseUnsupportedScheme = "unsupported_scheme"
	CauseMalformed         = "malformed_url"
	CauseNotHTML           = "file_is_not_html"
	CauseTooLong           = "url_too_long"
)

// maxTargetBytes keeps a target inside one forwarded single-instance message.
const maxTargetBytes = 4000

// Target is a target the OS handed over that Gormlin accepted.
type Target struct {
	// URL is the exact address to open.
	URL string
	// Scheme and Host are all an INFO receipt may say about it.
	Scheme string
	Host   string
}

// RefusalError carries the receipt cause and the scheme that was refused.
type RefusalError struct {
	Cause  string
	Scheme string
}

func (e *RefusalError) Error() string {
	return "default browser: refused target (" + e.Cause + ", scheme " + e.Scheme + ")"
}

var schemeLike = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]+:`)

// LooksLikeTarget reports whether a command-line argument is something the OS
// is asking the browser to open: any URL with a scheme (a one-letter scheme is
// a Windows drive), or a path to an existing .htm/.html file. Other arguments
// are not this route's business.
func LooksLikeTarget(arg string) bool {
	if schemeLike.MatchString(arg) {
		return true
	}
	return htmlFileExists(arg)
}

// Normalize turns an existing bare .htm/.html path into its file: URL so the
// owner, which has a different working directory, opens the same file. Every
// other argument is returned unchanged.
func Normalize(arg string) string {
	if schemeLike.MatchString(arg) || !htmlFileExists(arg) {
		return arg
	}
	abs, err := filepath.Abs(arg)
	if err != nil {
		return arg
	}
	return FileURL(abs)
}

// Classify accepts http and https URLs and local .htm/.html files, and refuses
// everything else: other schemes, any other file, a malformed or oversize
// address.
func Classify(raw string) (Target, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) > maxTargetBytes {
		return Target{}, &RefusalError{Cause: CauseTooLong, Scheme: schemeOf(raw)}
	}
	if strings.ContainsAny(raw, "\x00\r\n\t ") || strings.ContainsFunc(raw, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return Target{}, &RefusalError{Cause: CauseMalformed, Scheme: schemeOf(raw)}
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return Target{}, &RefusalError{Cause: CauseMalformed, Scheme: schemeOf(raw)}
	}
	scheme := strings.ToLower(parsed.Scheme)
	switch scheme {
	case "http", "https":
		if parsed.Hostname() == "" {
			return Target{}, &RefusalError{Cause: CauseMalformed, Scheme: scheme}
		}
		return Target{URL: parsed.String(), Scheme: scheme, Host: strings.ToLower(parsed.Hostname())}, nil
	case "file":
		ext := strings.ToLower(filepath.Ext(parsed.Path))
		if ext != ".html" && ext != ".htm" {
			return Target{}, &RefusalError{Cause: CauseNotHTML, Scheme: scheme}
		}
		return Target{URL: parsed.String(), Scheme: scheme, Host: parsed.Host}, nil
	}
	return Target{}, &RefusalError{Cause: CauseUnsupportedScheme, Scheme: scheme}
}

// CauseOf names the receipt cause of a Classify error.
func CauseOf(err error) string {
	var refusal *RefusalError
	if errors.As(err, &refusal) {
		return refusal.Cause
	}
	return "unclassified"
}

func schemeOf(raw string) string {
	if match := schemeLike.FindString(raw); match != "" {
		return strings.ToLower(strings.TrimSuffix(match, ":"))
	}
	return ""
}

func htmlFileExists(arg string) bool {
	ext := strings.ToLower(filepath.Ext(arg))
	if ext != ".html" && ext != ".htm" {
		return false
	}
	info, err := os.Stat(arg)
	return err == nil && info.Mode().IsRegular()
}

// FileURL is the file: URL of an absolute path, the address a Browser tab
// opens for a local file.
func FileURL(abs string) string {
	path := filepath.ToSlash(abs)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path // C:/dir/page.html -> /C:/dir/page.html
	}
	return (&url.URL{Scheme: "file", Path: path}).String()
}
