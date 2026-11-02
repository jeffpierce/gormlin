//go:build darwin

package sandbox

import "strings"

const sandboxExec = "/usr/bin/sandbox-exec"

func wrap(l launchSpec, exe string, args []string) (wrapped, error) {
	out := []string{"-p", sbplProfile(l), exe}
	return wrapped{exe: sandboxExec, args: append(out, args...), mechanism: "sandbox-exec"}, nil
}

// sbplProfile allows everything, then limits writes to the workspace, temp and
// tool cache (full tier: no write limit), then denies the protected paths.
// Later rules win, so the denials come last.
func sbplProfile(l launchSpec) string {
	var b strings.Builder
	b.WriteString("(version 1)\n(allow default)\n")
	if !l.full {
		b.WriteString("(deny file-write*)\n(allow file-write* ")
		for _, p := range []string{l.workspace, l.temp, l.cache} {
			b.WriteString("(subpath " + sbplQuote(p) + ") ")
		}
		b.WriteString("(literal \"/dev/null\") (literal \"/dev/zero\") (literal \"/dev/tty\") (regex #\"^/dev/fd/\"))\n")
	}
	for _, m := range l.masked {
		b.WriteString("(deny file-read* file-write* (subpath " + sbplQuote(m) + "))\n")
	}
	return b.String()
}

func sbplQuote(p string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(p) + `"`
}
