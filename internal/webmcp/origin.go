package webmcp

import (
	"net/url"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxOriginBytes = 1024

// originOf computes the consent origin from the native frame URL: scheme://host
// [:port] for http and https, file:// plus the absolute path for files. It
// returns cause scheme_unsupported for any other scheme and origin_too_long for
// an origin over 1024 bytes; origin is empty then.
func originOf(frameURL string) (origin, cause string) {
	u, err := url.Parse(frameURL)
	if err != nil || u.Opaque != "" {
		return "", seam.WebMCPCauseSchemeUnsupported
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		if u.Host == "" {
			return "", seam.WebMCPCauseSchemeUnsupported
		}
		origin = strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
	case "file":
		origin = "file://" + u.Path
	default:
		return "", seam.WebMCPCauseSchemeUnsupported
	}
	if len(origin) > maxOriginBytes {
		return "", seam.WebMCPCauseOriginTooLong
	}
	return origin, ""
}

// schemeCause says why a tab whose URL we know has no registry entry: the
// scheme never gets a polyfill, or it should have and has not reported.
func schemeCause(tabURL string) string {
	if _, cause := originOf(tabURL); cause == seam.WebMCPCauseSchemeUnsupported {
		return cause
	}
	return seam.WebMCPCauseNotInstalled
}

// redactURL is the URL as shown and logged: no query, fragment or user info,
// at most 1024 bytes. The redaction itself is the injected
// shell.RedactNavigationURL.
func (s *Service) redactURL(raw string) string {
	out, _ := clipBytes(s.cfg.RedactURL(raw), maxOriginBytes)
	return out
}

// pagePath is the path of a native URL with no query, for the discovery index.
func pagePath(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	p := u.Path
	if p == "" {
		p = "/"
	}
	out, _ := clipBytes(p, 256)
	return out
}
