package diag

import (
	"regexp"
	"strings"
)

// Credential names are words, not substrings. Preserve common compact spellings
// as well as snake, dotted, kebab and camel case (including APIKey).
func credentialName(name string) bool {
	previous := ""
	for part := range strings.FieldsFuncSeq(name, func(r rune) bool { return r == '_' || r == '-' || r == '.' || r == ' ' }) {
		// A deliberately mixed-case spelling of an entire word is still sensitive.
		folded := strings.ToLower(part)
		if credentialWord(folded) {
			return true
		}
		if folded == "token" || folded == "api" || folded == "key" || folded == "private" || folded == "access" {
			part = folded
		}
		for len(part) > 0 {
			end := 1
			for end < len(part) {
				if upper(part[end]) && (lower(part[end-1]) || end+1 < len(part) && lower(part[end+1])) {
					break
				}
				end++
			}
			word := strings.ToLower(part[:end])
			part = part[end:]
			if previous == "token" && word != "count" && word != "budget" {
				return true
			}
			if credentialWord(word) {
				return true
			}
			if word == "key" && (previous == "api" || previous == "private" || previous == "access") {
				return true
			}
			previous = word
		}
	}
	return previous == "token"
}

func credentialWord(word string) bool {
	switch word {
	case "authorization", "proxyauthorization", "cookie", "setcookie", "password", "passwd", "credential", "credentials",
		"secret", "privatekey", "apikey", "accesskey",
		"accesstoken", "refreshtoken", "authtoken", "clientsecret":
		return true
	}
	return false
}

func upper(c byte) bool { return c >= 'A' && c <= 'Z' }
func lower(c byte) bool { return c >= 'a' && c <= 'z' }

var scalarPattern = regexp.MustCompile(`^(?:[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?|true|false|null)$`)

func plainScalar(value string) bool {
	if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
		value = value[1 : len(value)-1]
	}
	return scalarPattern.MatchString(value)
}
