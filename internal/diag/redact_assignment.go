package diag

import (
	"regexp"
	"strings"
)

// Match userinfo itself, independent of the scheme or its absence. Do not
// consume host, port or path. A plain email has no password separator.
var userInfoPattern = regexp.MustCompile(`(?:[a-zA-Z][a-zA-Z0-9+.-]*://[^/@\s:]*|[^/@\s:"'{}]+):([^/@\s]+)@`)

func userInfoRedactions(text string) (spans []jsonRedaction) {
	if !strings.Contains(text, "@") {
		return nil
	}
	for _, m := range userInfoPattern.FindAllStringSubmatchIndex(text, -1) {
		spans = append(spans, jsonRedaction{m[2], m[3], redactedValue})
	}
	return spans
}

var assignmentValue = regexp.MustCompile(`^(?:"(?:\\.|[^"\\\r\n])*"|'[^'\r\n]*'|[^\s,;]+)`)
var authScheme = regexp.MustCompile(`(?i)^(?:bearer|basic|token)\s+`)

// Start from delimiters rather than matching whole assignments: an ordinary
// outer key (e.g. command=...) must not swallow a nested password=... .
func assignmentRedactions(text string, preserve bool) (spans []jsonRedaction) {
	for i := 0; i < len(text); i++ {
		if text[i] != ':' && text[i] != '=' {
			continue
		}
		end := i
		for end > 0 && strings.ContainsRune(" \t\r\n\f", rune(text[end-1])) {
			end--
		}
		key := end
		for key > 0 {
			c := text[key-1]
			if !lower(c) && !upper(c) && !(c >= '0' && c <= '9') && c != '_' && c != '-' && c != '.' {
				break
			}
			key--
		}
		name := text[key:end]
		if !credentialName(name) {
			continue
		}
		start := jsonSpace(text, i+1)
		value := text[start:]
		// A username can itself be a credential word. Leave its already
		// masked userinfo alone so the endpoint survives both projections.
		if text[i] == ':' && start == i+1 {
			maskedPassword := strings.HasPrefix(value, redactedValue+"@")
			if preserve {
				maskedPassword = strings.HasPrefix(value, "*") && strings.HasPrefix(strings.TrimLeft(value, "*"), "@")
			}
			if maskedPassword || strings.HasPrefix(value, "//") {
				continue
			}
		}
		scheme := authScheme.FindString(value)
		if scheme != "" && (strings.HasSuffix(strings.ToLower(name), "authorization") || strings.EqualFold(strings.TrimSpace(scheme), "bearer")) {
			value = value[len(scheme):]
		}
		match := assignmentValue.FindString(value)
		if match == "" {
			continue
		}
		finish := len(text) - len(value) + len(match)
		if plainScalar(text[start:finish]) {
			continue
		}
		if preserve {
			start = key
		}
		spans = append(spans, jsonRedaction{start, finish, redactedValue})
		i = finish - 1
	}
	return spans
}
