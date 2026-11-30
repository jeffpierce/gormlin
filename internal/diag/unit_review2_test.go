package diag

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Field values get the same scrub as cause text, and a field's key decides
// its value at every depth: a credential or transcript-bearing key loses its
// value in a group, a map or a struct as at the top.
func TestUnitFieldRedactionIsConsistentAtEveryDepth(t *testing.T) {
	type request struct {
		Model  string
		Prompt string
		Auth   map[string]string
	}
	line := jsonUnit(t, func(u *Unit) error {
		u.Set("upstream", "GET https://synthuser:SYNTH-PW-21@example.test with Cookie: sid=SYNTH-COOKIE-22")
		u.Set("prompt_preview", "SYNTH-TRANSCRIPT-23")
		u.Set("request", request{Model: "synth-model", Prompt: "SYNTH-TRANSCRIPT-24",
			Auth: map[string]string{"api_key": "SYNTH-KEY-25", "scheme": "bearer"}})
		u.Set("headers", map[string]any{"Cookie": "SYNTH-COOKIE-26", "accept": "json"})
		u.Set("attempt", slog.GroupValue(slog.String("message_body", "SYNTH-TRANSCRIPT-27"),
			slog.String("client_secret", "SYNTH-SECRET-28"), slog.Int("status", 400)))
		u.Set("input_tokens", 42)
		return errWork
	})
	mustNotLeak(t, line, "SYNTH-")
	for _, want := range []string{`"input_tokens":42`, `synth-model`, `bearer`, `\"accept\":\"json\"`,
		`\"status\":400`, `"prompt_preview":"<redacted>"`, `https://synthuser:<redacted>@example.test`} {
		if !strings.Contains(line, want) {
			t.Fatalf("event lacks %s: %s", want, line)
		}
	}
}

// A typed error joined with other failures keeps them: the typed cause comes
// first, the siblings follow in the chain.
func TestUnitTypedJoinKeepsSiblingFailures(t *testing.T) {
	typed := seam.TypedError{Code: "ERR-SYNTH-REFUSED", Message: "synthetic preflight refused",
		UnderlyingCause: seam.UnderlyingCause{Source: "test", Type: "preflight_refused"}}
	line := jsonUnit(t, func(u *Unit) error {
		return errors.Join(typed, fmt.Errorf("close body: %w", errors.New("synthetic reset by peer")))
	})
	for _, want := range []string{`"code":"ERR-SYNTH-REFUSED"`, `"close body: synthetic reset by peer"`, `"synthetic reset by peer"`} {
		if !strings.Contains(line, want) {
			t.Fatalf("event lacks %s: %s", want, line)
		}
	}
}

// A logger derived with With that already carries canonical keys writes each
// key once, with the event's value; its other context is kept, and context
// added after a group stays in that group.
func TestUnitDerivedLoggerWritesEachCanonicalKeyOnce(t *testing.T) {
	var out bytes.Buffer
	log := slog.New(New(slog.NewJSONHandler(&out, &slog.HandlerOptions{Level: LevelTrace}))).
		With("module", "message", seam.KeyOperationID, "op-from-logger", "route", "synthetic").
		WithGroup("ctx").With("attempt", 2)
	func() (err error) {
		_, u := StartUnit(context.Background(), log, UnitSpec{Kind: "test.derived", Module: seam.ModuleDiag, OperationID: "op-synth-31"})
		defer u.End(&err)
		return errWork
	}()
	line := out.String()
	for key, n := range map[string]int{`"module":`: 1, `"operation_id":`: 1, `"unit_id":`: 1, `"route":"synthetic"`: 1} {
		if got := strings.Count(line, key); got != n {
			t.Fatalf("%s appears %d times, want %d: %s", key, got, n, line)
		}
	}
	for _, want := range []string{`"operation_id":"op-synth-31"`, `"module":"diag"`, `"ctx":{"attempt":2}`, `"unit_kind":"test.derived"`} {
		if !strings.Contains(line, want) {
			t.Fatalf("event lacks %s: %s", want, line)
		}
	}
	if strings.Contains(line, `"ctx":{"schema_version"`) {
		t.Fatalf("canonical keys landed inside the logger's group: %s", line)
	}
}

// A module-less routine end logged while the boot hold is armed is held, and
// written at release if the configured floor admits it.
func TestUnitModuleLessRoutineEventWaitsForTheBootHold(t *testing.T) {
	var out bytes.Buffer
	dh := New(slog.NewJSONHandler(&out, &slog.HandlerOptions{Level: LevelTrace}))
	dh.HoldBelowFloor(0)
	log := slog.New(dh)
	func() (err error) {
		_, u := StartUnit(context.Background(), log, UnitSpec{Kind: "test.boot_moduleless"})
		defer u.End(&err)
		u.SetOutcome(seam.UnitOutcomeNoop)
		return nil
	}()
	if strings.Contains(out.String(), "test.boot_moduleless") {
		t.Fatalf("written before the level was known: %s", out.String())
	}
	dh.SetLevel(slog.LevelInfo)
	if rel, _ := dh.ReleaseHeld(false); rel.Written != 1 {
		t.Fatalf("release = %+v, output %s", rel, out.String())
	}
	if !strings.Contains(out.String(), `"unit_kind":"test.boot_moduleless"`) || !strings.Contains(out.String(), `"held_until_level_known":true`) {
		t.Fatalf("held event not released: %s", out.String())
	}
}
