package config

// palace_tool_face_next_start_test.go — ruling 70's regression on the CONFIG side:
// "The Admin panel and the config authority's reply must SHOW that state ('takes
// effect at next start') rather than silently accept the edit."
//
// The expensive failure it protects is a silent one, which is why it is worth a
// test at all: the edit is accepted, durable and correct, the receipt says
// "Settings saved", and the face never starts. An operator with no note on that
// receipt cannot tell that outcome from a face that failed to bind, and the 2f
// round recorded exactly that as a question needing a ruling.
//
// WHAT IS AND IS NOT EXERCISED HERE. These tests drive the receipt shaping and the
// three-state composition fact directly, against the same applied message
// prepareControl sets (configAppliedMessage) rather than a copy of it. They do NOT
// open a ledger-backed Authority, because opening one in this tree hits the
// pre-existing "ledger: migration version gap at 13 (max 59)" failure that
// docs/claude-code-palace-2f-result-2026-09-22.md records across four packages — so
// the one line this cannot observe is prepareControl's call into
// notePalaceToolFaceNextStart. cmd/gormlin/toolface_next_start_test.go covers the
// other side of the same ruling, the bring-up receipt.

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// appliedReceipt is the receipt prepareControl hands to the note, byte for byte.
func appliedReceipt(revision uint64) seam.ConfigApplyReceipt {
	result := revision
	return seam.ConfigApplyReceipt{Outcome: "applied", Message: configAppliedMessage, ResultingRevision: &result}
}

func enabledFace() seam.FaceConfig {
	face := DefaultPalaceToolFace()
	face.Enabled = true
	return face
}

// A boot that composed NO face reports so, and the enabling edit's reply carries
// the note ON TOP OF the applied message — the edit really was saved, and the
// stored value really is what the next boot reads, so replacing the sentence rather
// than adding to it would be the opposite error.
func TestEnablingAFaceOnANoFaceBootSaysItTakesEffectAtNextStart(t *testing.T) {
	authority := NewAuthority(Defaults(), nil)
	authority.SetPalaceToolFaceRuntimePresent(false)

	receipt := appliedReceipt(4)
	authority.notePalaceToolFaceNextStart(&receipt, DefaultPalaceToolFace(), enabledFace())
	if !strings.Contains(receipt.Message, PalaceToolFaceNextStartNote) {
		t.Fatalf("the reply did not show the deferred state.\n got: %q\nwant it to contain: %q",
			receipt.Message, PalaceToolFaceNextStartNote)
	}
	if !strings.HasPrefix(receipt.Message, configAppliedMessage) {
		t.Errorf("the note replaced the applied message instead of adding to it: %q", receipt.Message)
	}
	if receipt.Outcome != "applied" || receipt.ResultingRevision == nil || receipt.ErrorCode != "" {
		t.Errorf("the note changed the outcome of an applied edit: %+v", receipt)
	}
}

// A boot that IS serving a face gets no note: the edit takes effect live through
// Rebind, and telling that operator to restart would be false.
func TestEnablingAFaceOnAServingBootGetsNoNote(t *testing.T) {
	authority := NewAuthority(Defaults(), nil)
	authority.SetPalaceToolFaceRuntimePresent(true)

	receipt := appliedReceipt(4)
	authority.notePalaceToolFaceNextStart(&receipt, DefaultPalaceToolFace(), enabledFace())
	if receipt.Message != configAppliedMessage {
		t.Fatalf("a boot with a composed face told the operator to restart: %q", receipt.Message)
	}
}

// An UNREPORTED composition is a third state and gets no note either. Guessing "no
// face" from silence would put the note on every edit made through a path with no
// composition root — the durable tests, and any host that has not brought a face up
// yet — which is asserting an unobserved state.
func TestAnUnreportedCompositionAddsNoNote(t *testing.T) {
	authority := NewAuthority(Defaults(), nil)

	receipt := appliedReceipt(4)
	authority.notePalaceToolFaceNextStart(&receipt, DefaultPalaceToolFace(), enabledFace())
	if receipt.Message != configAppliedMessage {
		t.Fatalf("an unreported composition was treated as no face: %q", receipt.Message)
	}
	if _, reported := authority.palaceToolFaceRuntimeReported(); reported {
		t.Error("a fresh authority claims a reported composition")
	}
	authority.SetPalaceToolFaceRuntimePresent(false)
	present, reported := authority.palaceToolFaceRuntimeReported()
	if !reported || present {
		t.Errorf("a reported absence read back as present=%v reported=%v", present, reported)
	}
}

// The note is for ENABLING only. A disable, an edit of a face that was already on,
// and no change at all are ordinary applies on any boot: the first needs no restart
// to take effect and the second is the live-rebind path.
func TestOnlyAnEnablingEditGetsTheNextStartNote(t *testing.T) {
	authority := NewAuthority(Defaults(), nil)
	authority.SetPalaceToolFaceRuntimePresent(false)

	relisten := enabledFace()
	relisten.Listen = "127.0.0.1:7788"

	for _, row := range []struct {
		name          string
		before, after seam.FaceConfig
	}{
		{"disable", enabledFace(), DefaultPalaceToolFace()},
		{"edit an already-enabled face", enabledFace(), relisten},
		{"no change at all", DefaultPalaceToolFace(), DefaultPalaceToolFace()},
	} {
		t.Run(row.name, func(t *testing.T) {
			receipt := appliedReceipt(4)
			authority.notePalaceToolFaceNextStart(&receipt, row.before, row.after)
			if receipt.Message != configAppliedMessage {
				t.Fatalf("%s carried the next-start note: %q", row.name, receipt.Message)
			}
		})
	}
}

// A REJECTED receipt never carries the note: nothing was stored, so there is no
// deferred effect to report, and adding one would read as a partial success.
func TestARejectedReceiptCarriesNoNextStartNote(t *testing.T) {
	authority := NewAuthority(Defaults(), nil)
	authority.SetPalaceToolFaceRuntimePresent(false)

	receipt := seam.ConfigApplyReceipt{Outcome: "rejected", Message: "Settings changed. Refresh."}
	authority.notePalaceToolFaceNextStart(&receipt, DefaultPalaceToolFace(), enabledFace())
	if strings.Contains(receipt.Message, PalaceToolFaceNextStartNote) {
		t.Fatalf("a rejected receipt claimed a deferred effect: %q", receipt.Message)
	}
}

// A nil authority and a nil receipt are both no-ops rather than panics: the report
// is made by a composition root that may not exist on every path.
func TestTheNextStartNoteIsNilSafe(t *testing.T) {
	var authority *Authority
	authority.SetPalaceToolFaceRuntimePresent(false)
	if present, reported := authority.palaceToolFaceRuntimeReported(); present || reported {
		t.Error("a nil authority reported a composition")
	}
	authority.notePalaceToolFaceNextStart(nil, DefaultPalaceToolFace(), enabledFace())
	NewAuthority(Defaults(), nil).notePalaceToolFaceNextStart(nil, DefaultPalaceToolFace(), enabledFace())
}
