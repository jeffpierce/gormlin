package config

import (
	"net/url"
	"regexp"
	"strings"
)

const appPermissionPrefix = "open_app_"

// Keep app-link keys exact, including punctuation. The OS adapter supports
// 2..63 scheme bytes, independently of the 64-byte ordinary permission limit.
var appPermissionScheme = regexp.MustCompile(`^[a-z][a-z0-9+.-]{1,62}$`)

// AppLinkPermissionName uses the same 2..63 canonical scheme boundary as
// applink.Scheme without importing platform launch code into configuration.
func AppLinkPermissionName(scheme string) (string, bool) {
	if !appPermissionScheme.MatchString(scheme) {
		return "", false
	}
	return appPermissionPrefix + scheme, true
}

// PagePermissionReceiptTarget never echoes malformed file data as an origin
// or identifier. Such rows remain removable without exposing their contents.
func PagePermissionReceiptTarget(origin, name string) (string, string) {
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.User != nil ||
		(parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
		origin = "unreadable_stored_origin"
	} else {
		origin = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(origin), "/"))
	}
	if PagePermissionNameState(name) == "invalid" || !pagePermissionName.MatchString(name) && !appPermissionScheme.MatchString(strings.TrimPrefix(name, appPermissionPrefix)) {
		name = "unreadable_stored_permission"
	}
	return origin, name
}

// PagePermissionNameState is a derived classification, never a second rule
// store. Legacy underscores cannot distinguish '+', '-' and '.' schemes.
func PagePermissionNameState(name string) string {
	if strings.HasPrefix(name, appPermissionPrefix) {
		suffix := strings.TrimPrefix(name, appPermissionPrefix)
		if strings.Contains(suffix, "_") {
			return "legacy_ambiguous"
		}
		if appPermissionScheme.MatchString(suffix) {
			return "active"
		}
		return "invalid"
	}
	if pagePermissionName.MatchString(name) {
		return "active"
	}
	return "invalid"
}
