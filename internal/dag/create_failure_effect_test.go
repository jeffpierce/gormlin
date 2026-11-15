package dag

import (
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCreateFailureEffectPreservesUncertainRunIdentity(t *testing.T) {
	unknown := &runWriteDispositionError{RunID: seam.OpaqueID("run"), AttemptedHere: true, Cause: errors.New("write could not be verified")}
	noWrite := &runWriteDispositionError{RunID: seam.OpaqueID("run"), Cause: errors.New("prewrite refusal")}
	for _, tc := range []struct {
		name, stage string
		err         error
		uncertain   bool
	}{
		{"entered writer", "write_run", unknown, true},
		{"untyped write failure", "write_run", errors.New("unclassified"), true},
		{"definite prewrite refusal", "write_run", noWrite, false},
		{"earlier failure", "binding_validation", errors.New("unavailable"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			effect := createFailureEffect(tc.stage, tc.err)
			if tc.uncertain && (!strings.Contains(effect, "not confirmed") || strings.Contains(effect, "no run was created")) {
				t.Fatalf("unconfirmed creation was misreported: %q", effect)
			}
			if !tc.uncertain && effect != "no run was created" {
				t.Fatalf("definite prewrite refusal was not identified: %q", effect)
			}
		})
	}
}

func TestCreateInsertErrorExposesUnconfirmedOriginalRun(t *testing.T) {
	cause := errors.New("synthetic write error")
	unknown := &runWriteDispositionError{RunID: "run-123", AttemptedHere: true, Cause: cause}
	err := createInsertError("run-123", unknown)
	var classified seam.TypedError
	if !errors.As(err, &classified) || classified.Code != seam.CodeDAGCreateUnconfirmed || !strings.Contains(classified.Message, "run-123") || !errors.Is(err, cause) {
		t.Fatalf("unconfirmed create lost its original identity or cause: %#v", err)
	}
	if effect := createFailureEffect("write_run", err); !strings.Contains(effect, "not confirmed") {
		t.Fatalf("wrapped uncertainty was misreported: %q", effect)
	}
	beforeWrite := &runWriteDispositionError{RunID: "run-123", Cause: cause}
	if got := createInsertError("run-123", beforeWrite); got != beforeWrite {
		t.Fatal("definite prewrite refusal was changed")
	}
	priorUnknown := &runWriteDispositionError{RunID: "new-run", Cause: held("run_catalog_unconfirmed", "an earlier run is uncertain")}
	err = createInsertError("new-run", priorUnknown)
	if !errors.As(err, &classified) || classified.Code != seam.CodeDAGCreateUnconfirmed ||
		!strings.Contains(classified.Message, "This run was not saved") || !strings.Contains(classified.Message, "preparation may have occurred") {
		t.Fatalf("earlier catalog uncertainty was misreported: %#v", err)
	}
	if effect := createFailureEffect("write_run", err); effect != "no run was created" {
		t.Fatalf("prewrite catalog hold misreported this run: %q", effect)
	}
}
