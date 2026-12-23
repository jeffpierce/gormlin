package diag

import (
	"encoding/json"
	"strings"
	"testing"
)

// maskRule pairs one of today's paths with what main did there (main_rule_test.go).
type maskRule struct {
	name      string
	today     func(string) string
	reference func(string) string
}

func firstOf(fn func(string) (string, int)) func(string) string {
	return func(text string) string { safe, _ := fn(text); return safe }
}

var maskRules = []maskRule{
	{"text", firstOf(RedactText), firstOf(mainRedactText)},
	{"summary", firstOf(RedactOperatorSummary), firstOf(mainRedactOperatorSummary)},
	{"length", firstOf(RedactTextPreservingLength), firstOf(mainRedactTextPreservingLength)},
	{"fragment", RedactFragmentPreservingLength, firstOf(mainRedactTextPreservingLength)},
}

const madeUp = "Zq7madeUpw9"

// Names that hold a secret, as words. Every one is hidden in every spelling.
var secretNames = []string{
	"rapidapi key", "serpapi key", "newsapi key", "weatherapi key", "scraperapi key", "openapi key", "x rapidapi key", "my api key",
	"openai api key", "api key", "x api key", "minio secretkey", "aws secretkey", "secret", "token", "client secret", "github token", "bot token",
	"db password", "passwd", "private key", "access key", "ssh passphrase", "credential", "cookie", "set cookie", "authorization",
	"proxy authorization", "access token", "npm token", "secret max tokens", "credential source password",
}

// Names that say something about a credential. What main hides of them stays
// hidden, the rest is readable.
var aboutNames = []string{
	"session token id", "secret id", "token value", "token type", "token expires at", "token origin", "authorization origin", "credential names",
	"credential receipt id", "password reauth cause", "password min length", "credential helper", "secretary", "cookie mode",
}

// The names on the exception list, as words, one per entry of harmlessNames.
var harmlessSpellings = []string{
	"max tokens", "min tokens", "limit tokens", "price per million tokens",
	"token count", "token counts", "prompt token count", "token budget", "token limit", "token usage", "token estimate", "token total", "token window",
	"token size", "token cost", "token price", "token rate",
}

// spellings writes a name with each separator and in each case.
func spellings(words string) []string {
	parts := strings.Fields(words)
	title := func(s string) string { return strings.ToUpper(s[:1]) + s[1:] }
	camel, pascal := parts[0], title(parts[0])
	for _, part := range parts[1:] {
		camel, pascal = camel+title(part), pascal+title(part)
	}
	out := []string{camel, pascal}
	for _, separator := range []string{"_", "-", "."} {
		name := strings.Join(parts, separator)
		out = append(out, name, strings.ToUpper(name))
	}
	return out
}

func compactSpellings(words string) []string {
	name := strings.ReplaceAll(words, " ", "")
	return []string{name, strings.ToUpper(name)}
}

// written puts one name and value in every format the masking meets.
func written(name, value string) map[string]string {
	object := `{"id":7,"` + name + `":"` + value + `","ok":"yes"}`
	escaped, _ := json.Marshal("body " + object)
	forms := map[string]string{
		"env": name + "=" + value, "export": "export " + name + "=\"" + value + "\"\nPORT=80", "yaml": name + ": " + value, "yaml quoted": name + ": '" + value + "'",
		"yaml next line": name + ":\n  " + value + "\n", "json": object, "json spaced": strings.ReplaceAll(object, ":", ": "), "escaped json": string(escaped),
		"flag": "run --" + name + "=" + value + " --verbose", "query": "GET https://h.example.com/x?a=1&" + name + "=" + value, "header": "curl -H '" + name + ": " + value + "' https://h.example.com",
	}
	// Name and value on separate lines, the value with what base64 or a colon
	// puts at its end.
	for _, ending := range []string{"", "=", "==", ":"} {
		for _, sign := range []string{"=", " =", ":"} {
			for _, start := range []string{"", "export ", "--"} {
				lines := start + name + sign + "\n" + value + ending
				forms["next line "+start+sign+ending] = lines
				forms["next line, quoted "+start+sign+ending] = "echo \"" + lines + "\" ok"
				forms["next line, more after "+start+sign+ending] = strings.ReplaceAll(lines, "\n", "\r\n  ") + " \r\nPORT=80\r\n"
			}
		}
	}
	for _, parent := range []string{"settings", "credentials", "cookie", "apiKeys", "token", "secrets", "db_password"} {
		forms["yaml under "+parent] = parent + ":\n  " + name + ": " + value + "\n"
		forms["env under "+parent] = strings.ToUpper(parent) + "=\n" + name + "=" + value + "\n"
	}
	return forms
}

// Whatever main hid is hidden, unless its name is on the exception list, and
// the secret names are hidden also where main missed them.
func TestMainsRuleIsTheFloor(t *testing.T) {
	inputs, hiddenByMain := 0, 0
	check := func(name string, always bool) {
		for form, input := range written(name, madeUp) {
			for _, rule := range maskRules {
				inputs++
				// Under a name with nothing on its line, a line that is an
				// assignment is judged by its own name.
				alone := input
				if strings.Contains(form, " under ") {
					_, alone, _ = strings.Cut(input, "\n")
				}
				reference := !strings.Contains(rule.reference(alone), madeUp)
				if reference {
					hiddenByMain++
				}
				if got := rule.today(input); (always || reference) && strings.Contains(got, madeUp) {
					t.Errorf("%s, %s, %s: value shown (main hides it: %v)", spaced(name), form, rule.name, reference)
				}
			}
		}
	}
	for _, words := range secretNames {
		for _, name := range append(spellings(words), compactSpellings(words)...) {
			check(name, true)
			check(name+"1", true)
			if !strings.HasSuffix(strings.ToLower(name), "s") {
				check(name+"s", true)
			}
		}
	}
	for _, words := range aboutNames {
		for _, name := range append(spellings(words), compactSpellings(words)...) {
			check(name, false)
			check(name+"1", false)
		}
	}
	for _, words := range harmlessSpellings {
		for _, name := range compactSpellings(words) {
			check(name, false) // one word: the list does not name it
		}
		for _, name := range spellings(words) {
			check(name+"1", false)
		}
	}
	if hiddenByMain < inputs/4 {
		t.Fatalf("main hid %d of %d: the reference is not doing its part", hiddenByMain, inputs)
	}
	t.Logf("%d inputs, %d hidden by main", inputs, hiddenByMain)
}

// Every entry of the exception list is readable in every format.
func TestExceptionsAreShown(t *testing.T) {
	for _, words := range harmlessSpellings {
		for _, name := range spellings(words) {
			for form, input := range written(name, madeUp) {
				for _, rule := range maskRules {
					if form == "yaml under cookie" && rule.name == "summary" {
						continue // the summary drops all of a cookie header, as on main
					}
					if got := rule.today(input); !strings.Contains(got, madeUp) {
						t.Errorf("%s, %s, %s: value hidden", spaced(name), form, rule.name)
					}
				}
			}
		}
	}
}

// spaced keeps a failing name readable when this output is masked itself.
func spaced(name string) string { return strings.Join(strings.Split(name, ""), " ") }
