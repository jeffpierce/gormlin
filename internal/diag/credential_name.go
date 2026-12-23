package diag

import (
	"regexp"
	"strings"
	"unicode"
)

// Which names hide their value: every name main hid at 47a03bbb6, and every
// name whose last word says credential. What is shown all the same is named
// in credential_exception.go.

// The names main hid, word for word. They are the floor and the only copy:
// main_rule_test.go builds main's whole rule from them. Never take one out;
// a new name goes into credentialEndings.
const (
	mainAuthorizationNames = `authorization|proxy-authorization`
	mainTextNames          = `x-api-key|[A-Z0-9_]*API_KEY|[A-Z0-9_]*(?:PASSWORD|PASSWD)|[\w-]*token[\w-]*|[\w-]*secret[\w-]*`
)

var mainTextName = regexp.MustCompile(`(?i)\b(?:` + mainAuthorizationNames + `|` + mainTextNames + `)$`)
var mainKeyNormalizer = strings.NewReplacer("_", "", "-", "", " ", "")

func mainJSONKey(key string, summary bool) bool {
	key = strings.ToLower(mainKeyNormalizer.Replace(key))
	if summary {
		for _, word := range []string{"apikey", "token", "secret", "password", "credential", "cookie", "authorization", "body", "content", "transcript", "filedata", "filecontent", "base64"} {
			if strings.Contains(key, word) {
				return true
			}
		}
	}
	switch key {
	case "authorization", "proxyauthorization", "cookie", "setcookie", "password", "passwd", "credential", "credentials", "privatekey":
		return true
	}
	return strings.HasSuffix(key, "apikey") || strings.HasSuffix(key, "token") || strings.HasSuffix(key, "secret")
}

// credentialEndings is what a name ends in when its value is a credential,
// with case and separators gone, so RAPIDAPI_KEY, x-rapidapi-key and
// MINIO_SECRETKEY need no entry of their own. A name that only starts with one
// (credential_names, password_reauth_cause) says something about it.
var credentialEndings = []string{
	"password", "passwd", "passphrase", "secret", "token", "credential", "cookie", "authorization",
	"apikey", "accesskey", "privatekey", "secretkey",
}

// endsInCredential reads a compact name. A number, a plural s and "value" at
// the end do not count: TOKEN1, BOT_TOKENS, client_secret_value.
func endsInCredential(compact string) bool {
	compact = strings.TrimRight(compact, "0123456789")
	compact = strings.TrimSuffix(strings.TrimSuffix(compact, "value"), "s")
	for _, ending := range credentialEndings {
		if strings.HasSuffix(compact, ending) {
			return true
		}
	}
	return false
}

func compactName(name string) string {
	return strings.Map(func(r rune) rune {
		if nameSeparator(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, name)
}

// credentialName says whether the value after name in text is hidden.
func credentialName(name string) bool {
	return textNameHidden(name) && textNameHidden(withoutHarmlessNames(name))
}

func textNameHidden(name string) bool {
	return endsInCredential(compactName(name)) || mainTextName.MatchString(name)
}

// sensitiveJSONKey is the same for a JSON key. An operator summary hides more.
func sensitiveJSONKey(key string, summary bool) bool {
	return jsonKeyHidden(key, summary) && jsonKeyHidden(withoutHarmlessNames(key), summary)
}

func jsonKeyHidden(key string, summary bool) bool {
	key = compactName(key)
	return endsInCredential(key) || mainJSONKey(key, summary)
}

func nameSeparator(r rune) bool { return r == '_' || r == '-' || r == '.' || r == ' ' }

// nameWords spells a name as lower-case words with one space between them:
// maxOutputTokens, MAX_OUTPUT_TOKENS and max-output-tokens read the same. A
// digit is part of its word.
func nameWords(name string) string {
	var out strings.Builder
	for i := 0; i < len(name); i++ {
		c := name[i]
		if nameSeparator(rune(c)) {
			out.WriteByte(' ')
			continue
		}
		if i > 0 && upper(c) && (lower(name[i-1]) || upper(name[i-1]) && i+1 < len(name) && lower(name[i+1])) {
			out.WriteByte(' ')
		}
		out.WriteByte(c)
	}
	return strings.ToLower(out.String())
}

func upper(c byte) bool { return c >= 'A' && c <= 'Z' }
func lower(c byte) bool { return c >= 'a' && c <= 'z' }
func digit(c byte) bool { return c >= '0' && c <= '9' }
