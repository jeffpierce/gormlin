package teams

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
)

func TestTeamsTranscriptWakeBoundUsesDeliveryCreationTime(t *testing.T) {
	createdAt := time.Date(2026, 11, 30, 20, 0, 0, 0, time.UTC)
	want := createdAt.Add(-conversation.HistoricalTranscriptWakeMargin)
	if got := teamsTranscriptWakeNotBefore(createdAt); !got.Equal(want) {
		t.Fatalf("delivery wake bound = %s, want %s", got, want)
	}
	if got := teamsTranscriptWakeNotBefore(time.Time{}); !got.IsZero() {
		t.Fatalf("zero delivery time bound = %s, want unbounded lookup", got)
	}
}
