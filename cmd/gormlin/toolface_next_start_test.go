package main

// toolface_next_start_test.go — ruling 70's regression on the FACE side: a boot
// that composed no face states, on its own bring-up receipt, what a later enabling
// edit will and will not do, and reports that composition fact to the configuration
// authority so the authority's reply can say the same thing.
//
// W-native; no quarry provenance. The quarry's MCP face had no configuration
// authority and no bring-up receipt.
//
// Named split of cmd/gormlin/toolface_headless_test.go at the ruling-70 boundary,
// for CLAUDE.md's 300-line bound. That file keeps the composition and lifecycle
// assertions; this one carries the two halves of ruling 70's "SHOW that state".
//
// The failure being protected is silence. startToolFace used to `return nil` on a
// disabled selection, so a no-face boot left NOTHING in the log about the face at
// all — and internal/config's note only appears if this path reports the
// composition, which means a regression here silently un-reports the note too.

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
	if face := startToolFace(c, slog.New(slog.NewJSONHandler(&buf, nil))); face != nil {
		face.Close()
		t.Fatal("a face was constructed from a disabled selection")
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

// RULING 70, face half: the no-face boot emits one receipt naming the deferred
// effect, in the SAME words internal/config uses. Two spellings of one state is how
// an Admin panel and a settings reply come to disagree, so the constant is shared
// and this test reads it from internal/config rather than restating it.
func TestANoFaceBootReceiptShowsTheNextStartEffect(t *testing.T) {
	records := faceLogLines(t, faceComposition{flags: cliFlags{noWindow: true}})
	if len(records) != 1 {
		t.Fatalf("a no-face boot wrote %d receipt line(s), want exactly 1: %+v", len(records), records)
	}
	record := records[0]
	if record["stage"] != "tool-face-not-composed" {
		t.Errorf("stage = %v, want tool-face-not-composed", record["stage"])
	}
	if record["receipt"] != true || record["enabled"] != false {
		t.Errorf("the receipt does not report itself as a receipt for a disabled face: %+v", record)
	}
	if record["live_enable_effect"] != config.PalaceToolFaceNextStartNote {
		t.Errorf("live_enable_effect = %v,\nwant %q", record["live_enable_effect"],
			config.PalaceToolFaceNextStartNote)
	}
}

// The composition fact reaches the authority, which is what makes the CONFIG half of
// ruling 70 fire at all. The observation is the authority's own reply: an enabling
// edit's receipt carries the note after this call and not before it.
func TestANoFaceBootReportsItsCompositionToTheAuthority(t *testing.T) {
	authority := config.NewAuthority(config.Defaults(), slog.New(slog.DiscardHandler))
	before := authority.ApplyNoteForPalaceToolFaceEnable()
	if before != "" {
		t.Fatalf("an unreported authority already carries the note: %q", before)
	}

	if face := startToolFace(faceComposition{flags: cliFlags{noWindow: true}, configAuthority: authority},
		slog.New(slog.DiscardHandler)); face != nil {
		face.Close()
		t.Fatal("a face was constructed from a disabled selection")
	}

	if after := authority.ApplyNoteForPalaceToolFaceEnable(); after != config.PalaceToolFaceNextStartNote {
		t.Fatalf("after a no-face boot the authority's enabling reply carries %q, want %q",
			after, config.PalaceToolFaceNextStartNote)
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

// A nil authority is a real state (the face tests, and any path with no authority
// yet) and must not panic: the report is skipped and the receipt still names the
// deferred effect, because the receipt is what an operator reads either way.
func TestANoFaceBootWithNoAuthorityStillEmitsItsReceipt(t *testing.T) {
	records := faceLogLines(t, faceComposition{flags: cliFlags{noWindow: true}, configAuthority: nil})
	if len(records) != 1 || records[0]["live_enable_effect"] != config.PalaceToolFaceNextStartNote {
		t.Fatalf("a no-face boot with no authority did not emit its receipt: %+v", records)
	}
}
