// Package navredact is the one rule for a navigation URL in a receipt. It has
// no dependencies beyond the standard library, so packages that must build
// without the CEF SDK (internal/browser/library) can use it; internal/shell
// re-exports it as RedactNavigationURL.
package navredact

import "net/url"

// URL keeps the stable destination identity in diagnostics while removing
// query and fragment values. The initial URL carries autorun text in its
// query, and completed URLs can be supplied by page navigation; neither value
// belongs in a receipt. The returned value is for logging only; callers must
// keep using the original URL for navigation and callbacks.
func URL(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "<invalid-navigation-url>"
	}
	if u.Opaque != "" {
		return u.Scheme + ":<opaque-navigation-redacted>"
	}
	u.User = nil
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	u.RawFragment = ""
	return u.String()
}
