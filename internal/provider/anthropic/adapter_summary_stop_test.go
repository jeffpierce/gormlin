package anthropic

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestContextSummaryMaxTokensStopRemainsRetryable(t *testing.T) {
	var outcome seam.DispatchOutcome
	err := decodeFailed(slog.New(slog.NewTextHandler(io.Discard, nil)), context.Background(), &outcome,
		&StopReasonError{Reason: "max_tokens"}, nil, []byte(`{"max_tokens":2048}`), "request-id", ContextSummaryPurpose)
	if err == nil || outcome.Failure == nil || outcome.StopReason != seam.StopReasonMaxTokens {
		t.Fatalf("max_tokens summary stop lost its retry signal: outcome=%+v error=%v", outcome, err)
	}
	if outcome.Failure.UnderlyingCause.Reason != "context_summary_output_reserve_reached" {
		t.Fatalf("unexpected summary stop cause: %+v", outcome.Failure.UnderlyingCause)
	}
}
