package runartifacts

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestReadSourceKeepsTimedOutReviewHistoryIncompleteWithoutWarning(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	store := &Store{log: log}
	out := &catalogSnapshot{}
	err := seam.TypedError{
		Code:            seam.CodeRouteUnavailable,
		Message:         "Review history is still loading. Try again in a couple of seconds.",
		UnderlyingCause: seam.UnderlyingCause{Type: "review_loading", Reason: "review_loading"},
	}
	store.readSource("run", "review", out, func() error { return err })
	if len(out.Issues) != 1 || out.Issues[0].Code != "source_read_failed" {
		t.Fatalf("timed-out review history was not marked incomplete: %#v", out.Issues)
	}
	if !strings.Contains(logs.String(), "run artifact source waiting for review load") ||
		strings.Contains(logs.String(), "level=WARN") ||
		!strings.Contains(logs.String(), "list_marked_incomplete") {
		t.Fatalf("review timeout handling changed: %s", logs.String())
	}
}
