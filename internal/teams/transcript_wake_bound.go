package teams

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
)

// teamsTranscriptWakeNotBefore uses the delivery's durable creation time as
// the earliest possible wake write, with the shared margin for clock skew.
func teamsTranscriptWakeNotBefore(createdAt time.Time) time.Time {
	if createdAt.IsZero() {
		return time.Time{}
	}
	return createdAt.Add(-conversation.HistoricalTranscriptWakeMargin)
}
