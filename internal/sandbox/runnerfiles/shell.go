package runnerfiles

import (
	"slices"
	"strings"
)

// shellCommands takes a shell's command line apart into its commands, each as
// words. Quotes, separators and pipes are understood; variables, substitutions
// and loops are left as they are written, so what they stand for is not known.
// Windows shells join all their arguments, the others run the first.
func shellCommands(args []string, windows bool) [][]string {
	if len(args) == 0 {
		return nil
	}
	if windows && len(args) > 1 {
		var out [][]string
		var words []string
		for _, arg := range append(slices.Clone(args), "&") {
			if strings.Trim(arg, "&|;") != "" {
				words = append(words, arg)
			} else if len(words) > 0 {
				out, words = append(out, words), nil
			}
		}
		return out
	}
	var out [][]string
	var words []string
	var word strings.Builder
	quote, started, escaped := rune(0), false, false
	endWord := func() {
		if started {
			words = append(words, word.String())
		}
		word.Reset()
		started = false
	}
	for _, r := range args[0] + "\n" {
		switch {
		case escaped:
			word.WriteRune(r)
			started, escaped = true, false
		case r == '\\' && !windows && quote != '\'':
			escaped = true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote, started = r, true
		case strings.ContainsRune("&|;\r\n", r):
			endWord()
			if len(words) > 0 {
				out, words = append(out, words), nil
			}
		case r == ' ' || r == '\t':
			endWord()
		default:
			word.WriteRune(r)
			started = true
		}
	}
	return out
}

// changesFolder is the folder a cd command moves to.
func changesFolder(words []string) (string, bool) {
	switch strings.ToLower(words[0]) {
	case "cd", "chdir", "pushd", "set-location", "sl":
		if len(words) > 1 {
			return words[len(words)-1], true
		}
	}
	return "", false
}
