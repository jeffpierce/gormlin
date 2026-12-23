package diag

import (
	"regexp"
	"strings"
)

// A password in user:password@host, whatever the scheme. Host, port and path
// stay readable; a plain email has no password separator. A password can hold
// an "@" itself, so the last one before the path ends it.
var userInfoPattern = regexp.MustCompile(`(?:([a-zA-Z][a-zA-Z0-9+.-]*://)[^/@\s:]*|([^/@\s:"'{}()<>=,;]+)):([^/@\s]+(?:@[^/@\s"'<>,;(){}?#&]+)*)@`)

// Without a scheme the same shape is also an address or a package version
// (mailto:a@b.org, npm:react@18.2.0, image:tag@sha256:...), so what follows
// must look like a host.
var (
	bareHostPattern = regexp.MustCompile(`^(?:localhost\b|(?:tcp|unix)\(|\d{1,3}(?:\.\d{1,3}){3}\b|[\w-]+(?:\.[\w-]+)*:\d{1,5}\b|(?:[\w-]+\.)+[A-Za-z]{2,}\b)`)
	notAUser        = regexp.MustCompile(`(?i)^(?:mailto|sips?|xmpp|acct|to|cc|bcc|from|e-?mail|reply-to|sender|author|npm|jsr)$`)
	// What grep -n puts after the file name, and a compiler with a column.
	grepPosition = regexp.MustCompile(`^\d+:(?:\d+:)?`)
)

func userInfoRedactions(text string) (spans []jsonRedaction) {
	if !strings.Contains(text, "@") {
		return nil
	}
	for _, m := range userInfoPattern.FindAllStringSubmatchIndex(text, -1) {
		start, end := m[6], m[7]
		if m[2] < 0 {
			user := text[m[4]:m[5]]
			if position := grepPosition.FindString(text[start:end]); position != "" && (sourceFile.MatchString(user) || !credentialName(user)) {
				// CODEOWNERS:12:alice@example.org is an address in a file; in
				// notes.txt:12:bob:pw@host the password is what follows bob.
				start += len(position)
				colon := strings.IndexByte(text[start:end], ':')
				if colon < 0 {
					continue
				}
				user = text[start : start+colon]
				start += colon + 1
			}
			// password:Aa1@rest and log:password=Aa1@rest are assignments and
			// masked whole there, but an assignment ends at a comma.
			if value := afterCredentialName(text, start-1, end); value > 0 {
				if !strings.ContainsAny(text[value:end], ",;") {
					continue
				}
				start = value
			}
			if start == end || notAUser.MatchString(user) || !bareHostPattern.MatchString(text[m[1]:]) {
				continue
			}
		}
		spans = append(spans, jsonRedaction{start, end, redactedValue})
	}
	return spans
}

// afterCredentialName is where the value of the first credential's name
// between from and to starts, or 0.
func afterCredentialName(text string, from, to int) int {
	for i := from; i < to; i++ {
		if text[i] == ':' || text[i] == '=' {
			if start, end := nameBefore(text, i); credentialName(text[start:end]) {
				return i + 1
			}
		}
	}
	return 0
}
