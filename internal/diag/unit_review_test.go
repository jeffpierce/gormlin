package diag

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// jsonUnit runs work as one unit through diag's own Handler in front of a JSON
// sink at the default WARN floor, and returns what the sink wrote.
func jsonUnit(t *testing.T, work func(u *Unit) error) string {
	t.Helper()
	var out bytes.Buffer
	log := slog.New(New(slog.NewJSONHandler(&out, &slog.HandlerOptions{Level: LevelTrace})))
	func() (err error) {
		_, u := StartUnit(context.Background(), log, UnitSpec{Kind: "test.review", Module: seam.ModuleDiag})
		defer u.End(&err)
		return work(u)
	}()
	if !strings.Contains(out.String(), `"msg":"unit.end"`) {
		t.Fatalf("no unit event written: %q", out.String())
	}
	return out.String()
}

func mustNotLeak(t *testing.T, line string, secrets ...string) {
	t.Helper()
	for _, s := range secrets {
		if strings.Contains(line, s) {
			t.Fatalf("event exposes %q: %s", s, line)
		}
	}
}

type syntheticCreds struct {
	User     string
	Password string
}

// A field whose name says credential keeps its name and loses its value,
// whatever the value's kind; a struct keeps its field names for the redactor.
func TestUnitNamedCredentialFieldKeepsItsNameAndLosesItsValue(t *testing.T) {
	line := jsonUnit(t, func(u *Unit) error {
		u.Set("password", "SYNTH-PW-1")
		u.Set("api_key", "SYNTH-KEY-2")
		u.Set("Authorization", "SYNTH-AUTH-3")
		u.Set("client_secret", 1234567)
		u.Set("login", syntheticCreds{User: "someone", Password: "SYNTH-PW-5"})
		u.Set("input_tokens", 42)
		return errWork
	})
	mustNotLeak(t, line, "SYNTH-", "1234567")
	for _, want := range []string{`"password":"<redacted>"`, `"api_key":"<redacted>"`,
		`"Authorization":"<redacted>"`, `"client_secret":"<redacted>"`, `"input_tokens":42`, `\"User\":\"someone\"`} {
		if !strings.Contains(line, want) {
			t.Fatalf("event lacks %s: %s", want, line)
		}
	}
}

// The pre-redaction cut keeps redaction cost bounded and never exposes what
// the redactor would have caught in the whole text.
func TestUnitCutTextNeverExposesACredential(t *testing.T) {
	limit := 8 * maxDetailBytes
	key := "sk-ant-" + strings.Repeat("Q", 40)
	head := `{"password":"` + strings.Repeat("a", 4000) + `"} next `
	for name, detail := range map[string]string{
		// the cut leaves a JSON-encoded body's string open
		"open encoded body": `post failed: {"cmd":"{\"api_token\":\"SYNTH-TOKEN-4\",\"pad\":\"` +
			strings.Repeat("x", 5000) + `\"}"}`,
		// the body arrived already cut, with no cut of ours
		"arrived open": `post failed: {"cmd":"{\"api_token\":\"SYNTH-TOKEN-6\",\"pad\":\"x`,
		// redacting a long value shrinks the text and pulls the cut inside the bound
		"partial key": head + strings.Repeat(" ", limit-len(head)-16) + key + " tail",
	} {
		t.Run(name, func(t *testing.T) {
			line := jsonUnit(t, func(u *Unit) error {
				u.SetCause(seam.Cause{Source: "test", Detail: detail})
				return errWork
			})
			mustNotLeak(t, line, "SYNTH-", "sk-ant-Q")
			got := safeText(detail, maxDetailBytes)
			if len(got) > maxDetailBytes {
				t.Fatalf("detail is %d bytes, bound is %d", len(got), maxDetailBytes)
			}
		})
	}
	// An open string with no escapes is plain text the patterns read: kept.
	if got := safeText(`parse: unexpected "EOF near end`, maxDetailBytes); !strings.Contains(got, "EOF near end") {
		t.Fatalf("plain open string lost: %q", got)
	}
	// A closed encoded body is still decoded and redacted inside, as before.
	if got := safeText(`{"cmd":"{\"api_token\":\"SYNTH-TOKEN-7\"}"}`, maxDetailBytes); strings.Contains(got, "SYNTH") {
		t.Fatalf("closed encoded body leaked: %q", got)
	}
}

// The wire contract's TypedError keeps its cause and its cancellation
// severity whether it comes back as a value or a pointer, wrapped or not.
func TestUnitTypedErrorInEitherFormKeepsCauseAndSeverity(t *testing.T) {
	cancelled := seam.TypedError{Code: seam.CodeCancelled, Message: "stopped",
		UnderlyingCause: seam.UnderlyingCause{Source: "test", Type: "stop", Message: "operator stop"}}
	for name, err := range map[string]error{
		"value":           cancelled,
		"wrapped value":   fmt.Errorf("outer: %w", cancelled),
		"pointer":         &cancelled,
		"wrapped pointer": fmt.Errorf("outer: %w", &cancelled),
	} {
		t.Run(name, func(t *testing.T) {
			log, sink := unitLogger(slog.LevelWarn)
			func() (e error) {
				_, u := StartUnit(context.Background(), log, UnitSpec{Kind: "test.typed", Module: seam.ModuleDiag})
				defer u.End(&e)
				return err
			}()
			ev := onlyUnit(t, sink)
			wantField(t, ev, "outcome", "cancelled")
			wantField(t, ev, "cause.code", string(seam.CodeCancelled))
			wantField(t, ev, "cause.type", "stop")
			wantField(t, ev, "cause.detail", "stopped") // the operator-safe Message, never the underlying text
			// A cancellation with no recorded effect is a WARN (effect unknown),
			// the same as the value form, not a failure's ERROR.
			wantField(t, ev, "effect_state", "unknown")
			if lvl := unitRecords(sink)[0].Level; lvl != slog.LevelWarn {
				t.Fatalf("level = %v, want WARN", lvl)
			}
		})
	}
}

func TestUnitHostShutdownCancellationIsDebug(t *testing.T) {
	log, sink := unitLogger(slog.LevelDebug)
	_, u := StartUnit(context.Background(), log, UnitSpec{Kind: "tool.call", Module: seam.ModuleMessage})
	u.SetOutcome(seam.UnitOutcomeCancelled)
	u.SetEffect(seam.EffectNone)
	u.SetCause(seam.Cause{Code: seam.CodeCancelled, Source: "internal/message", Type: seam.HostShutdownCauseType, Detail: "context canceled"})
	u.Set("cancellation_cause_source", "context")
	u.Set("cancellation_cause_type", "canceled")
	u.Set("cancellation_cause_detail", "context canceled")
	u.End(nil)
	ev := onlyUnit(t, sink)
	wantField(t, ev, "outcome", "cancelled")
	wantField(t, ev, "cause.type", seam.HostShutdownCauseType)
	wantField(t, ev, "fields.cancellation_cause_type", "canceled")
	if lvl := unitRecords(sink)[0].Level; lvl != slog.LevelDebug {
		t.Fatalf("level = %v, want DEBUG", lvl)
	}
}

func TestHostShutdownCancellationDoesNotHideActionableOrUnknownEffect(t *testing.T) {
	for _, tc := range []struct {
		name       string
		effect     seam.EffectState
		actionable bool
		wantLevel  slog.Level
		wantRecord bool
	}{
		{name: "known effect receipt", effect: seam.EffectNone, wantLevel: slog.LevelDebug},
		{name: "unknown effect stays actionable", effect: seam.EffectUnknown, wantLevel: slog.LevelWarn, wantRecord: true},
		{name: "unset effect is not a debug receipt", effect: seam.EffectUnset, wantLevel: slog.LevelInfo},
		{name: "operator action stays visible", effect: seam.EffectNone, actionable: true, wantLevel: slog.LevelWarn, wantRecord: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			must, level := unitSeverity(seam.UnitOutcomeCancelled, tc.effect, false, tc.actionable, true)
			if must != tc.wantRecord || level != tc.wantLevel {
				t.Fatalf("unitSeverity = (%v, %v), want (%v, %v)", must, level, tc.wantRecord, tc.wantLevel)
			}
		})
	}
}

// An effect the producer set to something unnamed is unknown and visible at
// WARN; an omitted effect keeps its outcome-based default.
func TestUnitInvalidEffectIsUnknownAtWarn(t *testing.T) {
	end := func(floor slog.Level, effect seam.EffectState) *captureHandler {
		log, sink := unitLogger(floor)
		func() (e error) {
			_, u := StartUnit(context.Background(), log, UnitSpec{Kind: "test.effect", Module: seam.ModuleDiag})
			defer u.End(&e)
			u.SetOutcome(seam.UnitOutcomeRefused)
			u.SetEffect(effect)
			return nil
		}()
		return sink
	}
	sink := end(slog.LevelWarn, "committed-ish")
	ev := onlyUnit(t, sink)
	wantField(t, ev, "effect_state", "unknown")
	wantField(t, ev, "effect_invalid", "committed-ish")
	if lvl := unitRecords(sink)[0].Level; lvl != slog.LevelWarn {
		t.Fatalf("level = %v, want WARN", lvl)
	}
	if n := len(unitRecords(end(slog.LevelWarn, seam.EffectUnset))); n != 0 {
		t.Fatalf("an omitted effect on a refusal was written at WARN (%d events)", n)
	}
	wantField(t, onlyUnit(t, end(slog.LevelInfo, seam.EffectUnset)), "effect_state", "none")
}

// A listener that edits or keeps its event never reaches the sink's record.
func TestUnitListenerCannotReachTheSinkRecord(t *testing.T) {
	var kept UnitEvent
	SetUnitListener(func(ev UnitEvent) {
		for i := range ev.Fields {
			ev.Fields[i] = slog.String(ev.Fields[i].Key, "LISTENER-WROTE")
		}
		for i := range ev.Cause.Chain {
			ev.Cause.Chain[i] = "LISTENER-CHAIN"
		}
		kept = ev
	})
	defer SetUnitListener(nil)
	log, sink := unitLogger(slog.LevelWarn)
	func() (e error) {
		_, u := StartUnit(context.Background(), log, UnitSpec{Kind: "test.listener", Module: seam.ModuleDiag})
		defer u.End(&e)
		u.Set("f", "original")
		u.Count("n", 1)
		u.AddStage("s", time.Millisecond)
		return fmt.Errorf("outer: %w", errors.New("inner"))
	}()
	kept.Cause.Chain[0], kept.Fields[0] = "LATE-CHAIN", slog.String("f", "LATE")
	ev := onlyUnit(t, sink)
	wantField(t, ev, "fields.f", "original")
	chain, ok := ev["cause.chain"]
	if !ok || fmt.Sprint(chain.Any()) != "[inner]" {
		t.Fatalf("cause.chain = %v, want [inner]", chain)
	}
}
