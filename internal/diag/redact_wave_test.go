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
