package message

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestUnqualifiedPreparationFailureKeepsStepAndMessage(t *testing.T) {
	cause := prepStep(prepStepSealRetainedSrc, fmt.Errorf("retain exact context source: %w", errors.New("retained summary envelope exceeds 262144 bytes")))
	typed := contextPreparationFailure(cause, nil)
	if typed.Code != seam.CodeProtocolUnqualified {
		t.Fatalf("code=%s", typed.Code)
	}
	got := typed.UnderlyingCause
	if got.Source != "message.context" || got.Type != "seal_retained_source" || got.Reason != "seal_retained_source" ||
		got.Message != "retain exact context source: retained summary envelope exceeds 262144 bytes" {
		t.Fatalf("underlying cause=%+v", got)
	}
	if bare := contextPreparationFailure(errors.New("x"), nil); bare.UnderlyingCause.Reason != prepStepUnclassified {
		t.Fatalf("unnamed step reason=%q", bare.UnderlyingCause.Reason)
	}
}
