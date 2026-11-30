package diag

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Error text from outside a tool call (a fetch, a git remote, a curl in a
// script) reaches the unit's cause detail and chain. It gets the stricter
// operator-summary scrub: cookie headers, credential flags and URL user-info
// lose their values, and the rest of the text stays readable.
func TestUnitCauseDetailAndChainGetTheOperatorSummaryScrub(t *testing.T) {
	inner := errors.New(`curl --password SYNTH-PW-7 -H "Cookie: sid=SYNTH-COOKIE-8" failed`)
	mid := fmt.Errorf("fetch https://synthuser:SYNTH-PW-5@example.test/x: %w", inner)
	line := jsonUnit(t, func(u *Unit) error {
		return fmt.Errorf("sync remote: Cookie: session=SYNTH-COOKIE-6: %w", mid)
	})
	mustNotLeak(t, line, "SYNTH-")
	for _, want := range []string{`"detail":"sync remote: Cookie: <redacted>"`,
		`"fetch https://synthuser:<redacted>@example.test/x: curl --password <redacted> -H \"Cookie: <redacted>"`,
		`"curl --password <redacted> -H \"Cookie: <redacted>"`} {
		if !strings.Contains(line, want) {
			t.Fatalf("event lost readable text %q: %s", want, line)
		}
	}
}

// A panic value is free text too, and goes through the same scrub.
func TestUnitPanicDetailGetsTheOperatorSummaryScrub(t *testing.T) {
	log, sink := unitLogger(slog.LevelWarn)
	func() {
		defer func() { _ = recover() }()
		func() (err error) {
			_, u := StartUnit(context.Background(), log, UnitSpec{Kind: "test.panic", Module: seam.ModuleDiag})
			defer u.End(&err)
			panic("dial https://synthuser:SYNTH-PW-9@example.test --token SYNTH-TOK-10 failed")
		}()
	}()
	got := onlyUnit(t, sink)
	detail := got["cause.detail"].String()
	if strings.Contains(detail, "SYNTH-") || !strings.Contains(detail, "https://synthuser:<redacted>@example.test --token <redacted> failed") {
		t.Fatalf("panic detail not scrubbed: %q", detail)
	}
}
