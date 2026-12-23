package diag

import (
	"strings"
	"testing"
)

var maskPaths = []func(string) (string, int){RedactText, RedactOperatorSummary, RedactTextPreservingLength}

func TestMaskAssignments(t *testing.T) {
	type assignment struct {
		name, value string
		mask        bool
	}
	cases := []assignment{
		{"token_count", "many", false},
		{"max_tokens", "4096", false},
		{"token_budget", "200000", false},
		{"input_tokens", "5", false},
		{"secretary", "Alice", true}, // main hides it, and no exception names it
		{"keyboard", "qwerty", false},
		{"password", "-4.2e+3", true},
		{"max_tokens", "auto", false},
		{"LimitTokens", "firstNumber(message)", false},
		{"token_limit", "high", false},
		{"tokenUsage", "low", false},
		{"pin_token", "493021", true},
		{"secret", "true", false},
		{"token", "null", false},
		{"Authorization", "false", false},
		{"token_count", "sk-" + strings.Repeat("z", 34), true},
	}
	for _, key := range strings.Fields("db_password clientSecret client_secret_value API_KEY access-key tls.privateKey x-api-key refreshToken secret_key Authorization proxyAuthorization Set-Cookie credentials passwd SeCrEt pAsSwOrD session.ToKeN APIKey dbpassword npmtoken githubToken secrets passwords access_tokens apiKeys ssh_passphrase sessionsecret") {
		cases = append(cases, assignment{key, "fakeWord", true})
	}
	for _, tc := range cases {
		for _, input := range []string{tc.name + "=" + tc.value, tc.name + ": " + tc.value, `{"` + tc.name + `":"` + tc.value + `"}`} {
			for i, fn := range maskPaths {
				got, n := fn(input)
				if (n > 0) != tc.mask || tc.mask && strings.Contains(got, tc.value) || !tc.mask && got != input || i == 2 && len(got) != len(input) {
					t.Errorf("%s path %d mask=%v count=%d", tc.name, i, tc.mask, n)
				}
			}
		}
	}
	for _, fn := range maskPaths {
		const scalars = `{"input_tokens": 5,"password":null,"secret":false}`
		if got, _ := fn(scalars); got != scalars {
			t.Error("masked JSON scalar")
		}
	}
}

func TestMaskUserInfo(t *testing.T) {
	for _, prefix := range []string{"postgres://", "git+ssh://", "https://", ""} {
		for i, fn := range maskPaths {
			input := `{"dsn":"` + prefix + `bob:madeUp@host:5432/db","email":"bob@example.org"}`
			got, n := fn(input)
			if n != 1 || strings.Contains(got, "madeUp") || !strings.Contains(got, prefix+"bob:") || !strings.Contains(got, "@host:5432/db") || !strings.Contains(got, "bob@example.org") || i == 2 && len(got) != len(input) {
				t.Errorf("%q path %d count=%d", prefix, i, n)
			}
		}
	}
}

func TestUserInfoWithoutASchemeNeedsAHost(t *testing.T) {
	for i, fn := range maskPaths {
		for _, plain := range []string{"mailto:jeff@example.org", "To:jeff@example.org", "npm:react@18.2.0", "npm:react@18.2.0-rc.next",
			"registry/app:1.4@sha256:9f86d081884c7d65", "see main.go:12@head", "git@example.org:me/repo.git"} {
			if got, n := fn(plain); n != 0 || got != plain {
				t.Errorf("path %d masked %q as %q", i, plain, got)
			}
		}
		for _, secret := range []string{"bob:madeUp@db.example.org/x", "bob:madeUp@localhost", "bob:madeUp@10.0.0.7", "bob:madeUp@tcp(db:3306)/x", "dsn=bob:madeUp@db:5432"} {
			if got, n := fn(secret); n != 1 || strings.Contains(got, "madeUp") {
				t.Errorf("path %d left %q as %q", i, secret, got)
			}
		}
	}
}

func TestMaskUserInfoKeepsEndpoint(t *testing.T) {
	for _, fn := range maskPaths {
		got, n := fn("postgres://token:1234@host/db")
		if n != 1 || strings.Contains(got, "1234") || !strings.HasSuffix(got, "@host/db") {
			t.Error("numeric URL password or endpoint masking wrong")
		}
	}
}

func TestMaskKeyAllocations(t *testing.T) {
	if n := testing.AllocsPerRun(100, func() { sensitiveJSONKey("request_id", false) }); n > 1 {
		t.Errorf("ordinary key: %.0f allocations", n)
	}
}

func BenchmarkMaskLine(b *testing.B) {
	for name, line := range map[string]string{"plain": "request completed operation_id=req-42 status=ok elapsed_ms=31", "json": `{"operation_id":"req-42","status":"ok","elapsed_ms":31}`} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				RedactText(line)
			}
		})
	}
}
