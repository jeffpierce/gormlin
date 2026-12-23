package diag

import (
	"regexp"
	"strings"
)

// A quoted value with more text against its closing quote is one shell word.
var assignmentValue = regexp.MustCompile(`^(?:(?:"(?:\\.|[^"\\\r\n])*"|'[^'\r\n]*')(?:[\w/+=@-][^\s,;]*)?|[^\s,;]+)`)
var authScheme = regexp.MustCompile(`(?i)^(?:bearer|basic|token)\s+`)
var bearerRest = regexp.MustCompile(`(?i)^(?:\s+bearer)*\s+[^\s,;]+`)

// Start from delimiters rather than matching whole assignments: an ordinary
// outer key (e.g. command=...) must not swallow a nested password=... .
func assignmentRedactions(text string, preserve bool) (spans []jsonRedaction) {
	for i := 0; i < len(text); i++ {
		if text[i] != ':' && text[i] != '=' {
			continue
		}
		key, end := nameBefore(text, i)
		name := text[key:end]
		if !credentialName(name) {
			continue
		}
		after := i + len(operatorAt(text[i:]))
		start := skipBlanks(text, after, " \t")
		if start == len(text) || text[start] == '\r' || text[start] == '\n' {
			// No value on the line of its name. The next line is a value only
			// when it has no name of its own; otherwise the scan goes on there.
			start = skipBlanks(text, start, " \t\r\n\f")
			if startsOwnName(text[start:], text[i]) {
				continue
			}
		} else {
			start = skipBlanks(text, start, " \t\f")
		}
		value := text[start:]
		// A username can itself be a credential word. Leave its already
		// masked userinfo alone so the endpoint survives both projections.
		if text[i] == ':' && start == i+1 && strings.HasSuffix(text[:key], "://") {
			maskedPassword := strings.HasPrefix(value, redactedValue+"@")
			if preserve {
				maskedPassword = strings.HasPrefix(value, "*") && strings.HasPrefix(strings.TrimLeft(value, "*"), "@")
			}
			if maskedPassword {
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
		// Env files, flags and queries have no blank before the value, so there
		// nothing is ever taken for code.
		if noValue(text[start:finish]) || tokenCount(name, match) || start > after && harmlessText(name, text[i:after], text[start:], match) {
			continue
		}
		if len(match) >= 6 && strings.EqualFold(match[len(match)-6:], "bearer") {
			// credentials=Authorization:Bearer x: without its "Bearer" the token
			// would not be recognised afterwards.
			rest := bearerRest.FindString(text[finish:])
			finish += len(rest)
			match += rest
		}
		if preserve {
			start = key
		}
		spans = append(spans, jsonRedaction{start, finish, redactedValue})
		i = finish - 1
		if last := match[len(match)-1]; last == ':' || last == '=' {
			i-- // "token: password: x": the masked word can itself be a name
		}
	}
	return spans
}

// nameBefore is the name that ends at the delimiter at i, blanks left out.
func nameBefore(text string, i int) (start, end int) {
	for end = i; end > 0 && strings.IndexByte(" \t\r\n\f", text[end-1]) >= 0; end-- {
	}
	for start = end; start > 0; start-- {
		c := text[start-1]
		if !lower(c) && !upper(c) && !digit(c) && c != '_' && c != '-' && c != '.' {
			break
		}
	}
	return start, end
}

// operatorAt reads a delimiter with what belongs to it, so that the value of
// "token := x", "token == x" and ":token => x" is x and not the second sign.
func operatorAt(text string) string {
	for _, operator := range []string{":=", "===", "==", "=>"} {
		if strings.HasPrefix(text, operator) {
			return operator
		}
	}
	return text[:1]
}

func skipBlanks(text string, i int, blanks string) int {
	for i < len(text) && strings.IndexByte(blanks, text[i]) >= 0 {
		i++
	}
	return i
}

var ownName = regexp.MustCompile(`^(?:- +)*["']?([\w.-]+)["']?([ \t]*)([:=])([ \t]*)["']?[^\s"':=,;)}\]\\@]`)

// startsOwnName says whether line, the first text after a name with nothing on
// its own line, is an assignment and not that name's value. Something has to
// follow the sign, and not a closing quote or bracket: "Zq7=" and "Zq7:" are a
// value that ends in one. parent is the delimiter of the empty name: under "NAME=" any assignment is the next
// variable; under "name:" a value may hold a "=" (base64) or a ":" itself, so
// only a YAML key or another credential's name counts.
func startsOwnName(line string, parent byte) bool {
	m := ownName.FindStringSubmatch(line)
	if m == nil {
		return false
	}
	if m[3] == ":" {
		return m[4] != "" || credentialName(m[1])
	}
	// "Zq7= more" is a value and a word, "a = b" and "a=b" are assignments.
	return (m[2] == "") == (m[4] == "") && (parent == '=' || credentialName(m[1]))
}
