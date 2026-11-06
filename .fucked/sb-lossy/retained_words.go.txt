package contextplan

import "strings"

// classifyWord applies the word rules of the retained-text grammar in order.
func classifyWord(w string) tokenKind {
	switch {
	case isURLWord(w):
		return tokURL
	case isAssignmentWord(w):
		return tokRecord
	case isPathWord(w):
		return tokPath
	case isVersionWord(w):
		return tokVersion
	case isNumberWord(w):
		return tokNumber
	case strings.ContainsAny(w, "0123456789"):
		return tokID
	}
	return tokProse
}

func isLetter(c byte) bool { return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' }
func isDigit(c byte) bool  { return c >= '0' && c <= '9' }

func isURLWord(w string) bool {
	i := strings.Index(w, "://")
	if i <= 0 || i+3 >= len(w) || !isLetter(w[0]) {
		return false
	}
	for j := 1; j < i; j++ {
		if c := w[j]; !isLetter(c) && !isDigit(c) && c != '+' && c != '.' && c != '-' {
			return false
		}
	}
	return true
}

func isAssignmentWord(w string) bool {
	w = strings.TrimPrefix(strings.TrimPrefix(w, "-"), "-")
	eq := strings.IndexByte(w, '=')
	if eq <= 0 || eq+1 >= len(w) || w[eq+1] == '=' || !(isLetter(w[0]) || w[0] == '_') {
		return false
	}
	for j := 1; j < eq; j++ {
		if c := w[j]; !isLetter(c) && !isDigit(c) && c != '_' && c != '.' && c != '-' {
			return false
		}
	}
	return true
}

func isPathWord(w string) bool {
	seps := strings.Count(w, "/") + strings.Count(w, `\`)
	if seps == 0 || !strings.ContainsFunc(w, func(r rune) bool { return r < 128 && (isLetter(byte(r)) || isDigit(byte(r))) }) {
		return false
	}
	for _, root := range []string{"/", "~/", "./", "../", `\\`} {
		if strings.HasPrefix(w, root) {
			return true
		}
	}
	if len(w) > 2 && isLetter(w[0]) && w[1] == ':' && (w[2] == '\\' || w[2] == '/') {
		return true
	}
	last := w[strings.LastIndexAny(w, `/\`)+1:]
	dot := strings.LastIndexByte(last, '.')
	return seps >= 2 || dot > 0 && dot < len(last)-1 && len(last)-dot-1 <= 8 && allAlnum(last[dot+1:])
}

func allAlnum(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isLetter(s[i]) && !isDigit(s[i]) {
			return false
		}
	}
	return s != ""
}

// digitRun returns the index after a run of digits starting at i.
func digitRun(w string, i int) int {
	for i < len(w) && isDigit(w[i]) {
		i++
	}
	return i
}

func isVersionWord(w string) bool {
	prefixed := w != "" && (w[0] == 'v' || w[0] == 'V')
	if prefixed {
		w = w[1:]
	}
	i := digitRun(w, 0)
	dots := 0
	for i > 0 && i+1 < len(w) && w[i] == '.' && isDigit(w[i+1]) {
		i = digitRun(w, i+1)
		dots++
	}
	if i == 0 || dots == 0 {
		return false
	}
	suffixed := i < len(w)
	if suffixed {
		if w[i] != '-' && w[i] != '+' || i+1 >= len(w) {
			return false
		}
		for j := i + 1; j < len(w); j++ {
			if c := w[j]; !isLetter(c) && !isDigit(c) && c != '.' && c != '-' && c != '+' {
				return false
			}
		}
	}
	return prefixed || dots >= 2 || suffixed
}

func isNumberWord(w string) bool {
	if len(w) > 2 && w[0] == '0' && (w[1] == 'x' || w[1] == 'X') {
		for j := 2; j < len(w); j++ {
			if c := w[j]; !isDigit(c) && !(c >= 'a' && c <= 'f') && !(c >= 'A' && c <= 'F') {
				return false
			}
		}
		return true
	}
	i := 0
	if i < len(w) && (w[i] == '-' || w[i] == '+') {
		i++
	}
	if i >= len(w) || !isDigit(w[i]) {
		return false
	}
	for i < len(w) && (isDigit(w[i]) || (w[i] == '_' || w[i] == ',') && i+1 < len(w) && isDigit(w[i+1])) {
		i++
	}
	if i+1 < len(w) && w[i] == '.' && isDigit(w[i+1]) {
		i = digitRun(w, i+1)
	}
	if i+1 < len(w) && (w[i] == 'e' || w[i] == 'E') {
		j := i + 1
		if w[j] == '-' || w[j] == '+' {
			j++
		}
		if k := digitRun(w, j); k > j {
			i = k
		}
	}
	unit := w[i:]
	if unit == "" || unit == "%" {
		return true
	}
	for j := 0; j < len(unit); j++ {
		if !isLetter(unit[j]) {
			return false
		}
	}
	return len(unit) <= 3
}
