package message

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextplan"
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

func TestRetainedEnvelopeOverLimitIsNamedSummaryFailure(t *testing.T) {
	_, err := contextplan.SealRetainedSummary("n", []contextplan.RetainedSourceExcerpt{{Source: "s", Text: strings.Repeat("x", 300<<10)}})
	typed := contextPreparationFailure(prepStep(prepStepSealRetainedSrc, fmt.Errorf("retain exact context source: %w", err)), nil)
	if typed.Code != seam.CodeContextSummaryFailed || typed.UnderlyingCause.Reason != "retained_source_too_large" {
		t.Fatalf("code=%s cause=%+v", typed.Code, typed.UnderlyingCause)
	}
	if !strings.Contains(typed.Message, "262,144") || !strings.Contains(typed.Message, "smaller reads") {
		t.Fatalf("message=%q", typed.Message)
	}
}
