package diag

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestBareCredentialShapesInLogLines(t *testing.T) {
	cases := []struct{ name, secret string }{
		{"jwt", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJzeW50aGV0aWMifQ.c2lnbmF0dXJlXw-"},
		{"aws", "AKIA1234567890ABCDEF"},
	}
	for _, prefix := range []string{"ghp_", "gho_", "ghu_", "ghs_", "ghr_"} {
		cases = append(cases, struct{ name, secret string }{prefix, prefix + strings.Repeat("Ab3_", 9)})
	}
	cases = append(cases, struct{ name, secret string }{"github-long", "ghp_" + strings.Repeat("A", 36) + "-"})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			line := "upstream rejected [" + tc.secret + "]; request_id=req-42"
			want := "upstream rejected [<redacted>]; request_id=req-42"
			if got, n := RedactText(line); got != want || n != 1 {
				t.Errorf("RedactText = (%q, %d), want (%q, 1)", got, n, want)
			}
			wantMasked := "upstream rejected [" + strings.Repeat("*", len(tc.secret)) + "]; request_id=req-42"
			if got, n := RedactTextPreservingLength(line); got != wantMasked || n != 1 {
				t.Errorf("RedactTextPreservingLength = (%q, %d), want (%q, 1)", got, n, wantMasked)
			}
		})
	}
}

func TestBareCredentialShapesPreserveOrdinaryLogValues(t *testing.T) {
	lines := []string{
		"digest=sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef commit=c17a8ece0f68e5ed8f26760b2cab54f3549f03dc",
		"id=AbCdEF0123456789_AbCdEF0123456789_AbCdEF0123456789 object=s3://bucket/0123456789abcdef0123456789abcdef/file.tar.gz",
		"invalid eyJheader.payload AKIA1234567890ABCDE ghp_" + strings.Repeat("A", 35),
		"longer-id AKIA1234567890ABCDEF0",
	}
	for _, line := range lines {
		if got, n := RedactText(line); got != line || n != 0 {
			t.Errorf("RedactText changed ordinary line: (%q, %d)", got, n)
		}
		if got, n := RedactTextPreservingLength(line); got != line || n != 0 {
			t.Errorf("RedactTextPreservingLength changed ordinary line: (%q, %d)", got, n)
		}
	}
}

func TestUnitCauseRedactsBareCredentialShapes(t *testing.T) {
	log, sink := unitLogger(LevelTrace)
	jwt := "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJzeW50aGV0aWMifQ.c2lnbmF0dXJl"
	aws := "AKIA1234567890ABCDEF"
	github := "ghp_" + strings.Repeat("Ab3c", 9)
	detail := "upstream rejected " + jwt + " " + aws + " " + github + "; object=s3://bucket/object-42"
	_, unit := StartUnit(context.Background(), log, UnitSpec{Kind: "test.bare.credentials"})
	unit.SetCause(seam.Cause{Code: seam.CodeProviderRejected, Detail: detail})
	err := errWork
	unit.End(&err)
	got := onlyUnit(t, sink)["cause.detail"].String()
	want := "upstream rejected <redacted> <redacted> <redacted>; object=s3://bucket/object-42"
	if got != want {
		t.Fatalf("unit cause = %q, want %q", got, want)
	}
}

func TestSharedProviderCredentialShapes(t *testing.T) {
	const ordinary = " digest=sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef commit=c17a8ece0f68e5ed8f26760b2cab54f3549f03dc request=01BX5ZZKBKACTAV9WEVGEMMVS0 object=gormlin-objects://sha256/0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	fake := strings.Repeat("Ab3_", 10) + "-"
	cases := map[string]string{
		"github-fine-grained": "github_pat_" + fake,
		"aws-sts":             "ASIA1234567890ABCDEF",
	}
	for _, prefix := range []string{"xoxa-", "xoxb-", "xoxp-", "xoxr-", "xoxs-"} {
		cases[prefix] = prefix + "1234-5678-Synthetic_abc-"
	}

	for name, secret := range cases {
		t.Run(name, func(t *testing.T) {
			line := "upstream rejected [" + secret + "]" + ordinary
			for _, mode := range []struct {
				name string
				fn   func(string) (string, int)
				mask string
			}{
				{"text", RedactText, "<redacted>"},
				{"length-preserving", RedactTextPreservingLength, strings.Repeat("*", len(secret))},
				{"summary", RedactOperatorSummary, "<redacted>"},
			} {
				if got, n := mode.fn(line); got != "upstream rejected ["+mode.mask+"]"+ordinary || n != 1 {
					t.Errorf("%s did not replace exactly one credential and preserve diagnostic identifiers", mode.name)
				}
			}
		})
	}
}

func TestSharedProviderCredentialsPreserveNonmatches(t *testing.T) {
	line := "incomplete ASIA1234567890ABCDE longer ASIA1234567890ABCDEF0 id-ASIA1234567890ABCDE0Z short github_pat_sample xoxb-1234 unrelated xoxz-1234567890ABCDEF"
	for _, fn := range []func(string) (string, int){RedactText, RedactTextPreservingLength, RedactOperatorSummary} {
		if got, n := fn(line); got != line || n != 0 {
			t.Errorf("ordinary identifiers changed: (%q, %d)", got, n)
		}
	}
}

func TestOperatorSummaryKeepsShortCredentialFallback(t *testing.T) {
	line := "upstream rejected [ghp_ABC012DEF345] [AKIAabc012DEF345]"
	if got, n := RedactOperatorSummary(line); got != "upstream rejected [<redacted>] [<redacted>]" || n != 2 {
		t.Errorf("operator summary no longer masks legacy short credential shapes")
	}
}
