package claudecode

import (
	"fmt"
	"strings"
)

const signInWindowTitle = "Gormlin: Claude Code sign-in"

func signInScript(executable string, args []string) ([]byte, error) {
	values := append([]string{executable}, args...)
	for _, value := range values {
		if strings.ContainsAny(value, "\x00\r\n") {
			return nil, fmt.Errorf("sign-in command contains a non-representable value")
		}
	}
	quoted := make([]string, 0, len(values))
	for _, value := range values {
		quoted = append(quoted, shellSingleQuote(value))
	}
	return []byte("#!/bin/sh\n" +
		"printf '\\033]0;" + signInWindowTitle + "\\007'\n" +
		strings.Join(quoted, " ") + "\n" +
		"status=$?\n" +
		"printf 'Claude Code sign-in finished (exit %s). You can close this window.\\n' \"$status\"\n"), nil
}

func shellSingleQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}
