package config

import (
	"net/url"
	"strings"
)

// renderConfiguredURL keeps useful scheme/presence diagnostics without exposing
// userinfo, paths, query values, fragments, or malformed URL text.
func renderConfiguredURL(raw string) string {
	if raw == "" {
		return "configured=false"
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "configured=true scheme=unparseable"
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https", "gormlin":
		return "configured=true scheme=" + strings.ToLower(parsed.Scheme)
	default:
		return "configured=true scheme=other"
	}
}
