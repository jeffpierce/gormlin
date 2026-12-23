package diag

import (
	"strings"
	"testing"
)

// One test for each finding of the first review of PR #182. Every value is made up.

type maskCase struct{ input, want string }

// expectMasked checks RedactText word for word, and that no other path shows
// the made-up value.
func expectMasked(t *testing.T, cases []maskCase) {
	t.Helper()
	for _, tc := range cases {
		if got, _ := RedactText(tc.input); got != tc.want {
			t.Errorf("input %s\n got %s\nwant %s", spaced(tc.input), spaced(got), spaced(tc.want))
		}
		for _, rule := range maskRules {
			if got := rule.today(tc.input); strings.Contains(got, madeUp) {
				t.Errorf("%s shows the value of %s", rule.name, spaced(tc.input))
			}
		}
	}
}

func expectShown(t *testing.T, inputs ...string) {
	t.Helper()
	for _, input := range inputs {
		for _, rule := range maskRules {
			if got := rule.today(input); got != input {
				t.Errorf("%s: %s became %s", rule.name, spaced(input), spaced(got))
			}
		}
	}
}

// expectAsOnMain is for text that main shows, though not in an operator summary.
func expectAsOnMain(t *testing.T, inputs ...string) {
	t.Helper()
	for _, input := range inputs {
		for _, rule := range maskRules {
			want := rule.reference(input)
			if rule.name != "summary" && want != input {
				t.Fatalf("%s: main hides %s", rule.name, spaced(input))
			}
			if got := rule.today(input); got != want {
				t.Errorf("%s: %s became %s", rule.name, spaced(input), spaced(got))
			}
		}
	}
}

func TestReview1ServiceAPIKeysInOneWord(t *testing.T) {
	expectMasked(t, []maskCase{
		{"RAPIDAPI_KEY=" + madeUp, "RAPIDAPI_KEY=<redacted>"},
		{"SERPAPI_KEY: " + madeUp, "SERPAPI_KEY: <redacted>"},
		{`{"x-rapidapi-key":"` + madeUp + `"}`, `{"x-rapidapi-key":"<redacted>"}`},
		{`{"APIkey":"` + madeUp + `","myAPIkey":"` + madeUp + `"}`, `{"APIkey":"<redacted>","myAPIkey":"<redacted>"}`},
	})
}

func TestReview2AParentKeyLeavesTheNextLine(t *testing.T) {
	expectMasked(t, []maskCase{
		{"credentials:\n  password: " + madeUp, "credentials:\n  password: <redacted>"},
		{"credentials:\r\n  db_password: " + madeUp + "\r\n", "credentials:\r\n  db_password: <redacted>\r\n"},
		{"cookie:\n  secret: " + madeUp, "cookie:\n  secret: <redacted>"},
		{"apiKeys:\n  token: " + madeUp, "apiKeys:\n  token: <redacted>"},
		{"token:\n  secrets:\n    password: " + madeUp, "token:\n  <redacted>\n    password: <redacted>"},
		{"secrets:\n  - password: " + madeUp, "secrets:\n  - password: <redacted>"},
		{"OPENAI_APIKEY=\nTOKEN: " + madeUp, "OPENAI_APIKEY=\nTOKEN: <redacted>"},
		{"OPENAI_API_KEY=\nGH_TOKEN=\nDB_HOST=db1\nDB_PASSWORD=" + madeUp, "OPENAI_API_KEY=\n<redacted>\nDB_HOST=db1\nDB_PASSWORD=<redacted>"},
		{"secrets:\n  region: west\n  token: " + madeUp, "secrets:\n  region: west\n  token: <redacted>"},
		// A line with no name of its own, or with nothing after its sign, is still the value, as on main.
		{"password:\n  " + madeUp, "password:\n  <redacted>"},
		{"token:\n  " + madeUp + "==", "token:\n  <redacted>"},
		// On one line the first word is masked and the scan does not lose the second name.
		{"token: password: " + madeUp, "token: <redacted> <redacted>"},
	})
}

// A masked word that ends in "Bearer", or in a closing quote with more text
// against it, takes the rest of the value with it.
func TestAMaskedWordTakesTheWholeValue(t *testing.T) {
	expectMasked(t, []maskCase{
		{"credentials=Authorization:Bearer " + madeUp + " ok", "credentials=<redacted> ok"},
		{"api_key: (Bearer " + madeUp + ") ok", "api_key: <redacted> ok"},
		{"token==''" + madeUp, "token==<redacted>"},
	})
}

func TestReview3CompactNumberedAndPluralNames(t *testing.T) {
	expectMasked(t, []maskCase{
		{"MINIO_SECRETKEY=" + madeUp, "MINIO_SECRETKEY=<redacted>"},
		{"aws_secretkey: " + madeUp, "aws_secretkey: <redacted>"},
		{"SECRET1=" + madeUp + " TOKEN1=" + madeUp, "SECRET1=<redacted> TOKEN1=<redacted>"},
		{"client_secret2=" + madeUp, "client_secret2=<redacted>"},
		{"GITHUB_TOKENS=" + madeUp + "\nBOT_TOKENS=" + madeUp, "GITHUB_TOKENS=<redacted>\nBOT_TOKENS=<redacted>"},
	})
}

func TestReview4CookiesInAJSONSummary(t *testing.T) {
	for _, name := range []string{"cookies", "tokens", "token1", "secret1"} {
		if got, _ := RedactOperatorSummary(`{"` + name + `":"sid=` + madeUp + `"}`); got != `{"`+name+`":"<redacted>"}` {
			t.Errorf("summary of %s: %s", spaced(name), spaced(got))
		}
	}
}

func TestReview5GormlinsOwnFieldsStayReadable(t *testing.T) {
	// An operator summary hides these in JSON, as on main.
	expectAsOnMain(t, `{"credential_reference_id":"cref-1","credential_generation":4,"credential_source":"env","credential_class":"oauth"}`,
		`{"redacted_credential_values":2,"api_key_id":"key-7"}`)
	expectShown(t,
		"credential_reference_id=cref-1 credential_generation=4 output_reserve_tokens=256 tokens=12",
		`{"tokens":4096,"max_tokens":8192}`, "CacheWrite5mTokens: 7, cache_write_1h_tokens: 9")
}

func TestReview6CausesAndCodeKeepTheirWords(t *testing.T) {
	expectShown(t, "load credentials: open /x: permission denied", `load credentials: open C:\x\y z.json: Access is denied.`,
		"refresh token: dial tcp 10.0.0.7:443: connection refused",
		"credential := route.Credential", "token := parse(raw)", `token := os.Getenv("GH_TOKEN")`, "if token == expected {", `if token == "" {`,
		"LimitTokens: firstNumber(message)", "Token: makeToken(ctx, raw),", "password = user.password")
	expectMasked(t, []maskCase{
		{`password := "` + madeUp + `"`, "password := <redacted>"},
		{"token := " + madeUp, "token := <redacted>"},
		{`if secret == "` + madeUp + `" {`, "if secret == <redacted> {"},
		{`:password => "` + madeUp + `"`, ":password => <redacted>"},
		{`token = sign("` + madeUp + `")`, "token = <redacted>"},
	})
	// No digit, no quote: only the place says that these are literals.
	for _, input := range []string{"password: hunter", "PASSWORD := hunter", "password=hunter(two)", "token:=hunter", "password: my.hunter", "password = hunter", "secret: hunter(two)three"} {
		for _, rule := range maskRules {
			if got := rule.today(input); strings.Contains(got, "hunter") {
				t.Errorf("%s shows a literal: %s", rule.name, spaced(got))
			}
		}
	}
}

func TestReview7GrepOutputKeepsLineAndAddress(t *testing.T) {
	expectShown(t, "CODEOWNERS:12:alice@example.com", "docs/OWNERS.md:12:7:alice@example.com",
		"internal/diag/credential_name.go:29: a line", "internal/token.go:12:3: undefined: x")
	expectMasked(t, []maskCase{
		{"notes.txt:12:bob:" + madeUp + "@db.example.org/x", "notes.txt:12:bob:<redacted>@db.example.org/x"},
		{"secret.go:12:bob:" + madeUp + "@db.example.org/x", "secret.go:12:bob:<redacted>@db.example.org/x"},
		{"token.go:12:token=" + madeUp, "token.go:12:token=<redacted>"},
	})
}

func TestReview8APasswordWithAnAtSign(t *testing.T) {
	expectMasked(t, []maskCase{
		{"password:Aa1@" + madeUp + ".example.com", "password:<redacted>"},
		{"postgres://bob:Aa1@" + madeUp + "@db.example.org:5432/x", "postgres://bob:<redacted>@db.example.org:5432/x"},
		{"postgres://token:Aa1@" + madeUp + "@db.example.org/x", "postgres://token:<redacted>@db.example.org/x"},
		{"log:password=Aa1@" + madeUp + ".example.com", "log:password=<redacted>"},
		{"password:Aa1," + madeUp + "@db.example.org", "password:<redacted>"},
		{"password:*@" + madeUp, "password:<redacted>"},
		{"password://" + madeUp, "password:<redacted>"},
	})
}
