package dag

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestOversizedWorkerTextPassesTheTextBound(t *testing.T) {
	s := &Store{log: slog.New(slog.DiscardHandler)}
	oversized := strings.Repeat("x", maxReportText+1)
	t.Run("report", func(t *testing.T) {
		if _, err := s.CompleteTask(context.Background(), seam.LiveControlActor{}, oversized); err == nil || !strings.Contains(err.Error(), "accepted worker identity is incomplete") {
			t.Fatalf("oversized report did not reach origin qualification: %v", err)
		}
	})
	t.Run("suggestion", func(t *testing.T) {
		if _, err := s.LogWorkerReport(context.Background(), seam.LiveControlActor{}, reportSuggested, oversized); err == nil || !strings.Contains(err.Error(), "accepted worker identity is incomplete") {
			t.Fatalf("oversized suggestion did not reach origin qualification: %v", err)
		}
	})
	t.Run("verdict", func(t *testing.T) {
		if _, err := s.LogReviewVerdict(context.Background(), seam.LiveControlActor{}, seam.DAGVerdictReject, oversized); err == nil || !strings.Contains(err.Error(), "accepted worker identity is incomplete") {
			t.Fatalf("oversized verdict did not reach origin qualification: %v", err)
		}
	})
}

func TestEmptySuggestionAndRejectReasonsStayRefused(t *testing.T) {
	s := &Store{log: slog.New(slog.DiscardHandler)}
	if _, err := s.LogWorkerReport(context.Background(), seam.LiveControlActor{}, reportSuggested, ""); err == nil || !strings.Contains(err.Error(), "worker report needs") {
		t.Fatalf("empty suggestion was not refused at the text field: %v", err)
	}
	if _, err := s.LogReviewVerdict(context.Background(), seam.LiveControlActor{}, seam.DAGVerdictReject, ""); err == nil || !strings.Contains(err.Error(), "reject verdict needs") {
		t.Fatalf("empty reject reasons were not refused at the text field: %v", err)
	}
}
