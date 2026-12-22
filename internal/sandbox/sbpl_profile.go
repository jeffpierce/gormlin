package sandbox

import (
	"path/filepath"
	"strings"
	"unicode"
)

// Seatbelt matches resolved paths. Place protected locations after the read
// and write grants so a credential inside any granted root remains denied.
func sbplProfile(l launchSpec) string {
	var b strings.Builder
	b.WriteString("(version 1)\n(allow default)\n")
	if l.project != nil {
		b.WriteString("(deny file-read* file-map-executable)\n(allow file-read* file-map-executable ")
		for _, root := range l.writeRoots() {
			b.WriteString("(subpath " + sbplQuote(root) + ") ")
		}
		for _, mount := range l.project.readOnly {
			b.WriteString("(subpath " + sbplQuote(mount.real) + ") ")
		}
		b.WriteString("(literal \"/dev/null\") (literal \"/dev/zero\") " +
			"(literal \"/dev/random\") (literal \"/dev/urandom\") (regex #\"^/dev/fd/\"))\n")
	}
	if !l.full {
		b.WriteString("(deny file-write*)\n(allow file-write* ")
		for _, p := range l.writeRoots() {
			b.WriteString("(subpath " + sbplQuote(p) + ") ")
		}
		b.WriteString("(literal \"/dev/null\") (literal \"/dev/zero\") (regex #\"^/dev/fd/\"))\n")
	}
	if l.project != nil {
		sbplProtected(&b, l)
	} else {
		for _, m := range l.masked {
			b.WriteString("(deny file-read* file-write* (subpath " + sbplQuote(m) + "))\n")
		}
	}
	// A command could type into the terminal Gormlin was started from
	// (TIOCSTI), and that shell would run it outside the sandbox. An open for
	// reading is enough for that, by /dev/tty or by the terminal's own name.
	b.WriteString("(deny file* (regex #\"^/dev/tty\"))\n")
	return b.String()
}

// sbplProtected closes the protected places. "file*" also covers making a hard
// link to one. The folders above one in the project can be used but not
// renamed, replaced or removed: another name would open the place.
func sbplProtected(b *strings.Builder, l launchSpec) {
	for _, path := range l.project.noWrite {
		b.WriteString("(deny file-write* (subpath " + sbplQuote(FirstMissing(path)) + "))\n")
	}
	for _, dir := range l.foldersToKeep() {
		b.WriteString("(deny file-write-unlink (literal " + sbplQuote(dir) + "))\n")
	}
	for _, deny := range l.project.denied {
		b.WriteString("(deny file* (subpath " + sbplQuote(deny.Path) + "))\n")
		// What is not there yet has no spelling of its own on a disk that
		// ignores case, so every spelling of its first missing part is closed.
		if missing := FirstMissing(deny.Path); within(l.workspace, filepath.Dir(missing)) {
			b.WriteString("(deny file* (subpath " + sbplQuote(missing) + ")" + sbplAnyCase(missing) + ")\n")
		}
	}
}

// sbplAnyCase matches path and what lies below it, with its last name in any
// letter case. A name with a quote has no regular expression in a profile.
func sbplAnyCase(path string) string {
	if strings.ContainsAny(path, "\"\n") {
		return ""
	}
	var b strings.Builder
	b.WriteString(" (regex #\"^")
	name := len(filepath.Dir(path))
	for i, r := range path {
		upper, lower := unicode.ToUpper(r), unicode.ToLower(r)
		switch {
		case i > name && upper != lower:
			b.WriteString("[" + string(upper) + string(lower) + "]")
		case strings.ContainsRune(`\.+*?()|[]{}^$`, r):
			b.WriteString(`\` + string(r))
		default:
			b.WriteRune(r)
		}
	}
	return b.String() + "(/|$)\")"
}

func sbplQuote(p string) string {
	return "\"" + strings.NewReplacer("\\", "\\\\", "\"", "\\\"").Replace(p) + "\""
}
