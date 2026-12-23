package diag

import (
	"regexp"
	"strings"
)

// harmlessNames is the one table of names main hid that never are a secret,
// whatever their value, written as nameWords spells them. Only the matched
// words are excused: secret_max_tokens still has "secret" and stays hidden.
var harmlessNames = regexp.MustCompile(`\b(?:` + strings.Join([]string{
	// A limit can be a word (max_tokens: auto) and a price a fraction. All
	// other counts are told by their number, see tokenCount.
	`(?:max|min|limit|million) tokens`,
	`token (?:counts?|budget|limit|usage|estimate|total|window|size|cost|price|rate)`,
}, "|") + `)\b`)

// withoutHarmlessNames leaves a name with none of these words as it is.
func withoutHarmlessNames(name string) string {
	words := nameWords(name)
	if !harmlessNames.MatchString(words) {
		return name
	}
	return strings.ReplaceAll(harmlessNames.ReplaceAllString(words, " "), " ", "_")
}

// tokenOwner is the word in front of "tokens" that makes them credentials,
// next to those of credentialEndings.
var tokenOwner = regexp.MustCompile(`(?:access|refresh|auth|bearer|session|csrf|secret|(?:^| )(?:id|bot|api)) ?$`)

var modelUsage = regexp.MustCompile(`^tokens (?:in|out)\b`)

// countName: what ends in "tokens" (body_tokens, tokens) or starts with
// tokens_in or tokens_out is what a model read or wrote.
func countName(name string) bool {
	words := nameWords(name)
	front, ok := strings.CutSuffix(words, "tokens")
	return modelUsage.MatchString(words) || ok && !tokenOwner.MatchString(front) && !endsInCredential(compactName(front))
}

// tokenCount: such a name with nothing but a whole number is a count and is shown
// (gormlin_bugs:606). Any other value under it is not.
func tokenCount(name, value string) bool {
	return wholeNumber.MatchString(value) && countName(name)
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

const codePath = `[&*!]*[A-Za-z_]+(?:\.[A-Za-z_]+)*`

var (
	wholeNumber = regexp.MustCompile(`^"?\d{1,12}\W*$`) // 12, "12", 12)}
	// A call that closes on its line: LimitTokens: firstNumber(message).
	codeCall = regexp.MustCompile(`^` + codePath + `\([^\r\n]*?\)(?:[\s,;)}\].]|$)`)
	// The quoted word is the name of a variable, not its value.
	environmentCall = regexp.MustCompile(`^[A-Za-z_.]*(?:[Gg]etenv|LookupEnv)\("\w+"\)`)
	codeIdentifier  = regexp.MustCompile(`^` + codePath + `$`)
	// load credentials: open /x: permission denied. What follows the name is
	// the failed system call, as Go words it.
	systemError = regexp.MustCompile(`^(?:(?:open|stat|lstat|read|write|mkdir|remove|rename|readlink|chmod|fork/exec|CreateFile) (?:[/.~]|[A-Za-z]:\\|\\\\)[^\r\n]*: |(?:dial|read|write) (?:tcp|udp|unix)[46]? )`)
	// The cause of an error: keychain locked, exec: executable aws not found.
	prose = regexp.MustCompile(`^(?:[A-Z]?[a-z]+|[A-Z]+):?[ \t]+[A-Za-z]`)
)

// harmlessText says that what follows name, operator and a blank is not a
// literal. match is the first word of value. A digit or a quote in it means a
// literal.
func harmlessText(name, operator, value, match string) bool {
	value = value[:min(len(value), 512)] // a line of code, not a minified file
	if environmentCall.MatchString(value) || operator == ":" && systemError.MatchString(value) {
		return true
	}
	if operator == ":" && prose.MatchString(value) && !mainTextName.MatchString(name) {
		return true // never under a name main hid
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
