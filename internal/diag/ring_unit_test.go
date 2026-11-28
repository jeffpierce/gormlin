package diag

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type rowWant struct{ level, message, errorType, cause string }

// writeRingRecords writes a refused unit marked actionable (WARN), a failed
// unit (ERROR) and an old flat record through diag's own Handler, into a live
// ring and into a log file in the given format.
func writeRingRecords(t *testing.T, file slog.Handler) *Ring {
	t.Helper()
	ring := NewRing()
	log := slog.New(New(NewRingHandler(ring), file)).With("module", "message")
	func() (err error) {
		_, u := StartUnit(context.Background(), log, UnitSpec{Kind: "message.send", OperationID: "op-synth-1"})
		defer u.End(&err)
		u.SetOutcome(seam.UnitOutcomeRefused)
		u.MarkOperatorActionable()
		u.SetCause(seam.Cause{Code: "ERR-SYNTH-REFUSED", Source: "test", Type: "route_blocked",
			Detail: "synthetic route blocked; api_key=SYNTH-KEY-9"})
		return nil
	}()
	func() (err error) {
		_, u := StartUnit(context.Background(), log, UnitSpec{Kind: "tool.call", OperationID: "op-synth-2"})
		defer u.End(&err)
		return fmt.Errorf("synthetic dispatch failed: %w", seam.TypedError{Code: "ERR-SYNTH-FAILED",
			Message:         "synthetic upstream 502",
			UnderlyingCause: seam.UnderlyingCause{Source: "test", Type: "dispatch_failed", Message: "SYNTH-UPSTREAM-BODY"}})
	}()
	log.Warn("legacy.flat.failure", "operation_id", "op-synth-3", "error_type", "synthetic_type",
		"cause", "ERR-SYNTH-LEGACY: synthetic flat cause")
	return ring
}

var ringRowWants = map[string]rowWant{
	"op-synth-1": {"WARN", "message.send refused", "route_blocked", "ERR-SYNTH-REFUSED: synthetic route blocked; api_key=<redacted>"},
	"op-synth-2": {"ERROR", "tool.call failed; effect unknown", "dispatch_failed", "ERR-SYNTH-FAILED: synthetic upstream 502"},
	"op-synth-3": {"WARN", "legacy.flat.failure", "synthetic_type", "ERR-SYNTH-LEGACY: synthetic flat cause"},
}

func checkRows(t *testing.T, where string, rows []Entry) {
	t.Helper()
	if len(rows) != len(ringRowWants) {
		t.Fatalf("%s: %d rows, want %d", where, len(rows), len(ringRowWants))
	}
	for _, e := range rows {
		want, ok := ringRowWants[e.OperationID]
		if !ok {
			t.Fatalf("%s: unexpected row %+v", where, e)
		}
		got := rowWant{e.Level, e.Message, e.ErrorType, e.Cause}
		if got != want {
			t.Fatalf("%s: row %s = %+v, want %+v", where, e.OperationID, got, want)
		}
		if e.Module != "message" {
			t.Fatalf("%s: row %s module = %q", where, e.OperationID, e.Module)
		}
	}
}

// A unit event's Recent problems row names what ended, how, and why, from
// the nested cause, redacted; an old flat record reads exactly as before.
// Both hold for live rows and for rows read back from either log format.
func TestRingRowSummarisesUnitEventsAndKeepsFlatRecords(t *testing.T) {
	var jsonFile bytes.Buffer
	ring := writeRingRecords(t, slog.NewJSONHandler(&jsonFile, &slog.HandlerOptions{Level: LevelTrace}))
	live, _, _, _, _ := ring.Snapshot(0, 10)
	checkRows(t, "live", live)
	checkRows(t, "previous json", parsePrevious(jsonFile.Bytes()))

	var textFile bytes.Buffer
	writeRingRecords(t, slog.NewTextHandler(&textFile, &slog.HandlerOptions{Level: LevelTrace}))
	checkRows(t, "previous text", parsePreviousText(textFile.Bytes()))
}

// A flat cause on a unit.end record wins over the nested one, and a unit.end
// without kind or outcome is left alone.
func TestRingUnitRowKeepsWhatTheRecordGave(t *testing.T) {
	e := Entry{Message: UnitEventMessage, Cause: "flat given", Attrs: map[string]string{
		seam.KeyUnitKind: "k", seam.KeyOutcome: "failed", "cause.detail": "nested"}}
	projectUnitRow(&e)
	if e.Cause != "flat given" || e.Message != "k failed" {
		t.Fatalf("row = %+v", e)
	}
	bare := Entry{Message: UnitEventMessage, Attrs: map[string]string{}}
	projectUnitRow(&bare)
	if bare.Message != UnitEventMessage || bare.Cause != "" {
		t.Fatalf("bare row changed: %+v", bare)
	}
}

// A unit row read back from a file written before cause text got the
// operator-summary scrub is scrubbed on the way in.
func TestRingUnitRowFromAnOlderFileIsScrubbed(t *testing.T) {
	line := `{"time":"2026-11-27T00:00:00Z","level":"ERROR","msg":"unit.end","module":"message",` +
		`"unit_kind":"git.fetch","outcome":"failed","operation_id":"op-synth-4",` +
		`"cause":{"type":"exit_status","detail":"fetch https://synthuser:SYNTH-PW-11@example.test failed; Cookie: sid=SYNTH-COOKIE-12"}}` + "\n"
	rows := parsePrevious([]byte(line))
	if len(rows) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	want := "fetch https://synthuser:<redacted>@example.test failed; Cookie: <redacted>"
	if rows[0].Cause != want || rows[0].Message != "git.fetch failed" || rows[0].Attrs["cause.detail"] != want {
		t.Fatalf("row = %+v, want cause %q", rows[0], want)
	}
}

// An imported cause is scrubbed before it is clipped: a secret that the clip
// would cut away from what the redactor recognises (the user-info's "@", a
// key's tail) never survives as a fragment, in either log format.
func TestRingImportedCauseIsScrubbedBeforeTheClip(t *testing.T) {
	pad := strings.Repeat("x", MaxDiagnosticValue-30) // the clip falls just before the "@"
	detail := pad + " https://synthuser:SYNTH-PW-41@example.test"
	jsonLine := `{"time":"2026-11-27T00:00:00Z","level":"ERROR","msg":"unit.end","module":"message",` +
		`"unit_kind":"git.fetch","outcome":"failed","operation_id":"op-synth-5",` +
		`"cause":{"type":"exit_status","detail":"` + detail + `"}}` + "\n"
	flatLine := `{"time":"2026-11-27T00:00:00Z","level":"WARN","msg":"legacy.fetch","module":"message",` +
		`"operation_id":"op-synth-6","cause":"` + detail + `"}` + "\n"
	textLine := `time=2026-11-27T00:00:00Z level=ERROR msg=unit.end module=message unit_kind=git.fetch outcome=failed ` +
		`operation_id=op-synth-7 cause.type=exit_status cause.detail="` + detail + `"` + "\n"
	rows := append(parsePrevious([]byte(jsonLine+flatLine)), parsePreviousText([]byte(textLine))...)
	if len(rows) != 3 {
		t.Fatalf("rows = %+v", rows)
	}
	for _, e := range rows {
		for _, text := range []string{e.Cause, e.Attrs["cause"], e.Attrs["cause.detail"]} {
			if strings.Contains(text, "SYNTH-") {
				t.Fatalf("row %s keeps a fragment: %q", e.OperationID, text)
			}
		}
	}
}
