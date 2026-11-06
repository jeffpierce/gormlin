package message

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestUnqualifiedPreparationFailureKeepsStepAndMessage(t *testing.T) {
	cause := prepStep(prepStepSaveCheckpoint, fmt.Errorf("save prepared conversation context: %w", errors.New("checkpoint store refused")))
	typed := contextPreparationFailure(cause, nil)
	if typed.Code != seam.CodeProtocolUnqualified {
		t.Fatalf("code=%s", typed.Code)
	}
	got := typed.UnderlyingCause
	if got.Source != "message.context" || got.Type != "save_checkpoint" || got.Reason != "save_checkpoint" ||
		got.Message != "save prepared conversation context: checkpoint store refused" {
		t.Fatalf("underlying cause=%+v", got)
	}
	if bare := contextPreparationFailure(errors.New("x"), nil); bare.UnderlyingCause.Reason != prepStepUnclassified {
		t.Fatalf("unnamed step reason=%q", bare.UnderlyingCause.Reason)
	}
}
