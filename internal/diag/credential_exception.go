package diag

import (
	"regexp"
	"strings"
)

// harmlessNames is the one table of names that hold a credential word and are
// never a secret, written as nameWords spells them. Only the matched words are
// excused: secret_max_tokens still has "secret" and stays hidden.
var harmlessNames = regexp.MustCompile(`\b(?:` + strings.Join([]string{
	// Token counts, by the word in front: a model's usage and limits, which the
	// log is read for (gormlin_bugs:606). access_tokens and bot_tokens are not here.
	`(?:max|min|input|output|total|used|cached|prompt|completion|reasoning|thinking|context|window|budget|limit|reserve|threshold|usable|estimated|estimate|requested|observed|counted|planned|million) tokens`,
	// The same for the prompt cache. "read" and "write" alone can name a scope.
	`cache (?:read|write|creation)(?: ?\d+[mh])? tokens`,
	// Token counts, by the word behind.
	`token (?:counts?|budget|limit|usage|estimate|total|window|size|cost|price|rate)`,
	// Which credential was used, not the credential: Gormlin's own log fields.
	`(?:credential|api key) (?:ids?|references?|ref|generation|sources?|class)`,
	// How many values were masked.
	`redacted credential values`,
}, "|") + `)\b`)

func withoutHarmlessNames(name string) string {
	return harmlessNames.ReplaceAllString(nameWords(name), "|")
}

// Values that are not a secret under any name. The first two hold for JSON
// and text, the rest (harmlessText) only for text: a JSON value is a literal.

// noValue: there is nothing to hide. A number is not exempt, it can be a PIN.
func noValue(value string) bool {
	if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
		value = value[1 : len(value)-1]
	}
	return value == "true" || value == "false" || value == "null"
}

// bareCount: "tokens" with no other word and a whole number is a count
// (tokens=12 in the log). Any other value under it is hidden.
func bareCount(name, value string) bool {
	return strings.EqualFold(name, "tokens") && wholeNumber.MatchString(value)
}

const codePath = `[&*!]*[A-Za-z_]+(?:\.[A-Za-z_]+)*`

var (
	wholeNumber = regexp.MustCompile(`^\d{1,9}$`)
	// A call that closes on its line: LimitTokens: firstNumber(message).
	codeCall = regexp.MustCompile(`^` + codePath + `\([^\r\n]*?\)(?:[\s,;)}\].]|$)`)
	// The quoted word is the name of a variable, not its value.
	environmentCall = regexp.MustCompile(`^[A-Za-z_.]*(?:[Gg]etenv|LookupEnv)\("\w+"\)`)
	codeIdentifier  = regexp.MustCompile(`^` + codePath + `$`)
	// load credentials: open /x: permission denied. What follows the name is
	// the failed system call, as Go words it.
	systemError = regexp.MustCompile(`^(?:(?:open|stat|lstat|read|write|mkdir|remove|rename|readlink|chmod|fork/exec|CreateFile) (?:[/.~]|[A-Za-z]:\\|\\\\)[^\r\n]*: |(?:dial|read|write) (?:tcp|udp|unix)[46]? )`)
	// credential_name.go:29: names a line, as grep -n and compilers print it.
	sourceFile = regexp.MustCompile(`\.(?:go|tsx?|m?js|py|rs|cs|c|h|cpp|sh|ps1|sql|md|json|ya?ml|toml)$`)
	lineNumber = regexp.MustCompile(`^\d{1,6}(?:[:\s),-]|$)`)
)

// harmlessText says that what follows name and operator is not a literal. gap
// is whether a blank stands between the operator and the value: env files,
// flags and queries have none, so there nothing is ever taken for code. match
// is the first word of value. A digit or a quote in it means a literal.
func harmlessText(name, operator string, gap bool, value, match string) bool {
	if !gap {
		return operator == ":" && sourceFile.MatchString(name) && lineNumber.MatchString(value)
	}
	value = value[:min(len(value), 512)] // a line of code, not a minified file
	if environmentCall.MatchString(value) || operator == ":" && systemError.MatchString(value) {
		return true
	}
	code := operator == ":=" || operator == "==" || operator == "==="
	if code && match == `""` {
		return true // if token == "" {
	}
	if strings.ContainsAny(match, "\"'`0123456789") {
		return false
	}
	if codeCall.MatchString(value) {
		return true
	}
	match = strings.TrimRight(match, ")}")
	if !codeIdentifier.MatchString(match) {
		return false
	}
	if code {
		return name != strings.ToUpper(name) // TOKEN := word is a makefile, and a literal
	}
	// Token: opts.Token copies a field. A lone word can be the password itself.
	dot := strings.LastIndexByte(match, '.')
	return dot > 0 && strings.EqualFold(match[dot+1:], name[strings.LastIndexByte(name, '.')+1:])
}
