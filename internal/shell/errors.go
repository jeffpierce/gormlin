package shell

import "errors"

// ErrUnsupportedPlatform is returned on hosts without a CEF shell build.
var ErrUnsupportedPlatform = errors.New("shell: CEF host is unavailable on this platform")
