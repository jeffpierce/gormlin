package diag

import (
	"strings"
	"unicode"
)

// credentialWords is the one table of names whose value is hidden, in text, in
// JSON and in operator summaries. An entry counts anywhere in a name, after
// case and separators are gone, so compact, numbered and plural spellings
// (RAPIDAPI_KEY, x-rapidapi-key, MINIO_SECRETKEY, TOKEN1, BOT_TOKENS) need no
// entry of their own. What is not a secret is named in credential_exception.go.
var credentialWords = []string{
	"password", "passwd", "passphrase", // logins, databases, key files
	"secret",        // client_secret, secret_key, SECRET1
	"token",         // access_token, githubToken, GITHUB_TOKENS
	"apikey",        // every <service>API_KEY
	"accesskey",     // cloud key pairs
	"privatekey",    // key material
	"credential",    // credentials: as one value
	"cookie",        // a session is as good as a login
	"authorization", // the header, and the proxy's
}

// credentialName says whether the value under name is hidden.
func credentialName(name string) bool {
	return hasCredentialWord(name) && hasCredentialWord(withoutHarmlessNames(name))
}

func hasCredentialWord(name string) bool {
	compact := strings.Map(func(r rune) rune {
		if nameSeparator(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, name)
	for _, word := range credentialWords {
		if strings.Contains(compact, word) {
			return true
		}
	}
	return false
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
