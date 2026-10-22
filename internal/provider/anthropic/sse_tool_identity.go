package anthropic

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxToolIdentityBytes = 1024

func validToolIdentity(value string) bool {
	if value == "" || len(value) > maxToolIdentityBytes || !utf8.ValidString(value) {
		return false
	}
	return !strings.ContainsFunc(value, unicode.IsControl)
}
