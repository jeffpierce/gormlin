package diag

import "strings"

// Credential names are words, not substrings: snake, dotted, kebab and camel case
// (including APIKey), and compact spellings that end in a credential word.
func credentialName(name string) bool {
	previous := ""
	for part := range strings.FieldsFuncSeq(name, func(r rune) bool { return r == '_' || r == '-' || r == '.' || r == ' ' }) {
		// A deliberately mixed-case spelling of an entire word is still sensitive.
		folded := strings.ToLower(part)
		if wholeCredentialWord(folded) {
			return true
		}
		if folded == "token" || folded == "tokens" || folded == "api" || folded == "key" || folded == "private" || folded == "access" {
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
			if credentialWord(word) || previous == "token" && !tokenMeasure[word] ||
				(word == "key" || word == "keys") && (previous == "api" || previous == "private" || previous == "access") ||
				word == "tokens" && tokenOwner[previous] {
				return true
			}
			previous = word
		}
	}
	return previous == "token"
}

// A token is also what a model counts: token_budget and max_tokens are numbers
// a reader needs, access_tokens are credentials.
var (
	tokenMeasure = map[string]bool{"count": true, "counts": true, "budget": true, "limit": true, "usage": true, "estimate": true,
		"total": true, "window": true, "size": true, "cost": true, "price": true, "rate": true, "type": true, "kind": true}
	tokenOwner = map[string]bool{"access": true, "refresh": true, "auth": true, "api": true, "bearer": true, "session": true}
)

var credentialEndings = []string{"password", "passwd", "passphrase", "secret", "credential", "apikey", "accesskey", "privatekey", "token"}

// credentialWord takes one lower-case word. "token" alone depends on the word
// after it, and "tokens" on the word before it: credentialName decides those.
func credentialWord(word string) bool {
	if wholeCredentialWord(word) {
		return true
	}
	if word == "token" || word == "tokens" {
		return false
	}
	word = strings.TrimSuffix(word, "s")
	for _, ending := range credentialEndings {
		if strings.HasSuffix(word, ending) {
			return true
		}
	}
	return false
}

func wholeCredentialWord(word string) bool {
	switch word {
	case "authorization", "proxyauthorization", "cookie", "setcookie", "password", "secret":
		return true
	}
	return false
}

func upper(c byte) bool { return c >= 'A' && c <= 'Z' }
func lower(c byte) bool { return c >= 'a' && c <= 'z' }

// noValue says there is nothing to hide. A number is not exempt: it can be a PIN.
func noValue(value string) bool {
	if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
		value = value[1 : len(value)-1]
	}
	return value == "true" || value == "false" || value == "null"
}
