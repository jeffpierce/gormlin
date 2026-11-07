package config

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// An invalid settings edit's receipt carries the code in ErrorCode and the sentence alone in Message. Message used to
// be TypedError.Error() ("CODE: sentence"); Admin shows "code: message", so a blank face id put
// "ERR-CONFIG-INVALID: ERR-CONFIG-INVALID: …" on screen (witnessed on Linux, 0.9.1225+12448c7e, 2026-11-07).
func TestInvalidSettingsReceiptKeepsTheCodeOutOfTheMessage(t *testing.T) {
	a := NewAuthority(Defaults(), nil)
	faces := DefaultPalaceToolFaces()
	faces[0].ID = ""
	p, err := a.prepareControl(context.Background(), seam.ConfigApplyCommand{CommandID: "blank-face-id", Source: "test", ExpectedRevision: 1,
		Patch: seam.ConfigPatch{PalaceToolFaces: &faces}})
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	r := p.Receipt()
	if r.Outcome != "rejected" || r.ErrorCode != seam.CodeConfigInvalid {
		t.Fatalf("outcome=%q code=%q, want rejected %s", r.Outcome, r.ErrorCode, seam.CodeConfigInvalid)
	}
	if strings.Contains(r.Message, "ERR-") || !strings.Contains(r.Message, "blank id") {
		t.Fatalf("message = %q, want the sentence alone", r.Message)
	}
}
