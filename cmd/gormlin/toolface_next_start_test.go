package main

// Empty selections remain subscribed for live first-face activation.

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
)

// faceLogLines captures the receipts startToolFace writes, as decoded JSON records,
// so an assertion names a FIELD rather than matching a substring of a rendered line.
func faceLogLines(t *testing.T, c faceComposition) []map[string]any {
	t.Helper()
	var buf bytes.Buffer
	face := startToolFace(c, slog.New(slog.NewJSONHandler(&buf, nil)))
	if face == nil {
		t.Fatal("idle set not composed")
	}
	defer face.Close()
	if len(face.States()) != 0 {
		t.Fatal("idle set contains a listener")
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("a receipt line is not JSON: %q", line)
		}
		out = append(out, record)
	}
	return out
}

func TestANoFaceBootReceiptShowsIdleSet(t *testing.T) {
	records := faceLogLines(t, faceComposition{flags: cliFlags{noWindow: true}})
	if len(records) != 1 {
		t.Fatalf("a no-face boot wrote %d receipt line(s), want exactly 1: %+v", len(records), records)
	}
	record := records[0]
	if record["stage"] != "tool-face-idle" {
		t.Errorf("stage = %v, want tool-face-idle", record["stage"])
	}
	if record["receipt"] != true || record["enabled"] != false {
		t.Errorf("the receipt does not report itself as a receipt for a disabled face: %+v", record)
	}
	if record["live_enable_available"] != false {
		t.Fatal("nil authority cannot promise subscription")
	}
}

func TestANoFaceBootReportsItsCompositionToTheAuthority(t *testing.T) {
	authority := config.NewAuthority(config.Defaults(), slog.New(slog.DiscardHandler))
	before := authority.ApplyNoteForPalaceToolFaceEnable()
	if before != "" {
		t.Fatalf("an unreported authority already carries the note: %q", before)
	}

	face := startToolFace(faceComposition{flags: cliFlags{noWindow: true}, configAuthority: authority}, slog.New(slog.DiscardHandler))
	if face == nil {
		t.Fatal("idle set not composed")
	}
	defer face.Close()
	if after := authority.ApplyNoteForPalaceToolFaceEnable(); after != "" {
		t.Fatalf("idle set requires restart: %q", after)
	}

}

// A boot that DOES compose a face reports the opposite, so an enabling edit on it is
// never told to restart. The face is closed immediately; what is asserted is the
// report, not the listener.
func TestAComposedFaceReportsItselfPresent(t *testing.T) {
	authority := config.NewAuthority(config.Defaults(), slog.New(slog.DiscardHandler))
	face := startToolFace(faceComposition{flags: headlessFaceFlags(), revision: 1, configAuthority: authority},
		slog.New(slog.DiscardHandler))
	if face == nil {
		t.Fatal("no face was composed from an enabled selection")
	}
	defer face.Close()
	if note := authority.ApplyNoteForPalaceToolFaceEnable(); note != "" {
		t.Fatalf("a boot serving a face told the operator to restart: %q", note)
	}
}

func TestANoFaceBootWithNoAuthorityStillEmitsItsReceipt(t *testing.T) {
	records := faceLogLines(t, faceComposition{flags: cliFlags{noWindow: true}})
	if len(records) != 1 || records[0]["stage"] != "tool-face-idle" {
		t.Fatalf("missing idle receipt: %+v", records)
	}
}

// Exercise the same consumer invoked by the authority, starting from the
// genuinely empty composition rather than an already-running face.
func TestFirstFaceEnableFromIdleComposition(t *testing.T) {
	set := startToolFace(faceComposition{}, slog.New(slog.DiscardHandler))
	if set == nil {
		t.Fatal("idle set not composed")
	}
	defer set.Close()
	if err := toolFaceRebinder(set, nil, nil)(storedFaceSnapshot(2, witnessFace("first"))); err != nil {
		t.Fatal(err)
	}
	state := faceState(t, set, "first")
	if !state.Serving || state.ConfigRevision != 2 {
		t.Fatalf("first enable failed: %+v", state)
	}
}
