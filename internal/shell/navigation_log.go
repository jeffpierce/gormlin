package shell

import "github.com/jeffpierce/gormlin/internal/navredact"

// RedactNavigationURL keeps the stable destination identity in diagnostics
// while removing query and fragment values; see navredact.URL, which holds the
// rule so packages that build without the CEF SDK share it.
func RedactNavigationURL(raw string) string { return navredact.URL(raw) }
