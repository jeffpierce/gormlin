package mcpclient

import (
	"encoding/json"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// sessionIDMarker stands in for an MCP session id in any text Gormlin writes.
// A session id is a bearer of the server's session: whoever holds it can
// speak in that session, so it is never printed, not even in an event.
const sessionIDMarker = "[mcp-session]"

// sessionKey finds where a text names a session id: the SDK's "(session ID:
// %v)" and "mismatching session IDs %q and %q" (go-sdk v1.8.0
// mcp/streamable.go), the Mcp-Session-Id header, and the JSON or query forms
// a server may echo (sessionId, session_id), with the key itself possibly
// quoted or JSON-escaped. The value after it is read by scanSessionValue.
var sessionKey = regexp.MustCompile(`(?i)(?:mcp[-_])?session[-_ ]?ids?(?:\\?["'])?\s*[:=]?\s*`)

var sessionAnd = regexp.MustCompile(`^\s+and\s+`)

// scrubSessionID removes session ids from text: the caller's own (local) id
// in every encoding it could appear in, then every value written after a
// session-id key, which catches the peer's id in the SDK's mismatch error and
// ids the caller does not know. A quoted value is replaced to its closing
// quote, honouring escapes; a quote that never closes is replaced to the end
// of the text, since a lost tail is safe and a leaked id is not.
func scrubSessionID(text, sessionID string) string {
	for _, form := range sessionIDForms(sessionID) {
		text = strings.ReplaceAll(text, form, sessionIDMarker)
	}
	var out strings.Builder
	for {
		loc := sessionKey.FindStringIndex(text)
		if loc == nil {
			out.WriteString(text)
			return out.String()
		}
		out.WriteString(text[:loc[1]])
		rest := text[loc[1]:]
		parenthesised := loc[0] > 0 && text[loc[0]-1] == '('
		for {
			value := scanSessionValue(rest)
			if parenthesised && quoteOf(rest) == "" {
				// "(session ID: %v)": a bare id may itself hold ")", so it runs to
				// the ")" that closes the parenthesis, not the first one.
				value = closingParen(rest)
			}
			if value == 0 {
				break
			}
			if !strings.HasPrefix(rest, sessionIDMarker) {
				out.WriteString(quoteOf(rest[:value]) + sessionIDMarker + closingOf(rest[:value]))
			} else {
				out.WriteString(rest[:value])
			}
			rest = rest[value:]
			// "mismatching session IDs %q and %q": the second value too.
			if and := sessionAnd.FindString(rest); and != "" {
				out.WriteString(and)
				rest = rest[len(and):]
				continue
			}
			break
		}
		text = rest
	}
}

// sessionIDForms is the id as written raw, Go-quoted (%q), JSON-escaped,
// JSON-escaped twice (a JSON body carried inside a JSON string), and
// URL-encoded; longest first, so a form never leaves part of a longer one.
func sessionIDForms(id string) []string {
	if id == "" {
		return nil
	}
	seen := map[string]bool{}
	var forms []string
	add := func(form string) {
		if form != "" && !seen[form] {
			seen[form] = true
			forms = append(forms, form)
		}
	}
	jsonInner := func(s string) string {
		b, _ := json.Marshal(s)
		return string(b[1 : len(b)-1])
	}
	quoted := strconv.Quote(id)
	add(id)
	add(quoted[1 : len(quoted)-1])
	add(jsonInner(id))
	add(jsonInner(jsonInner(id)))
	add(url.QueryEscape(id))
	add(url.PathEscape(id))
	sort.SliceStable(forms, func(i, j int) bool { return len(forms[i]) > len(forms[j]) })
	return forms
}

// scanSessionValue is the length of the value at the start of text: a quoted
// string ("…", '…' or JSON-escaped \"…\") to its closing quote, or a bare
// token to the first space or delimiter. 0 when there is no value.
func scanSessionValue(text string) int {
	switch {
	case strings.HasPrefix(text, `\"`):
		for i := 2; i < len(text); i++ {
			if strings.HasPrefix(text[i:], `\\`) {
				i++
				continue
			}
			if strings.HasPrefix(text[i:], `\"`) {
				return i + 2
			}
		}
		return len(text)
	case strings.HasPrefix(text, `"`), strings.HasPrefix(text, `'`):
		quote := text[0]
		for i := 1; i < len(text); i++ {
			switch text[i] {
			case '\\':
				i++
			case quote:
				return i + 1
			}
		}
		return len(text)
	}
	return strings.IndexFunc(text+" ", func(r rune) bool {
		return r <= ' ' || strings.ContainsRune(`"',;&)}]\`, r)
	})
}

func quoteOf(value string) string {
	switch {
	case strings.HasPrefix(value, `\"`):
		return `\"`
	case strings.HasPrefix(value, `"`), strings.HasPrefix(value, `'`):
		return value[:1]
	}
	return ""
}

func closingOf(value string) string {
	q := quoteOf(value)
	if q != "" && len(value) > len(q) && strings.HasSuffix(value, q) {
		return q
	}
	return ""
}

// closingParen is where a bare "(session ID: X)" value ends: the first ")"
// followed by ":", ",", space or the end of the text; the whole text if none.
func closingParen(text string) int {
	for i := 0; i < len(text); i++ {
		if text[i] == ')' && (i+1 == len(text) || strings.ContainsRune(": ,\n\t", rune(text[i+1]))) {
			return i
		}
	}
	return len(text)
}
