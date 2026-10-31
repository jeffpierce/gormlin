package conversation

import (
	"context"
	"time"
)

// StreamCompactionPolicy and StreamCompactionPass describe one stream journal
// compaction run. The journal is in process and ends with the process, so a
// pass never has anything to compact; cmd/gormlin still schedules and reports
// passes through these types.
type StreamCompactionPolicy struct {
	SettledFor      time.Duration
	MaxOperations   int
	MaxDeliveryRows int
	Now             func() time.Time
}

type StreamCompactionPass struct {
	Operations         int64         `json:"operations"`
	Frames             int64         `json:"frames"`
	PayloadBytes       int64         `json:"payload_bytes"`
	Deliveries         int64         `json:"deliveries"`
	DetachedDeliveries int64         `json:"detached_deliveries"`
	HeldForDiscord     int64         `json:"held_for_discord"`
	Remaining          bool          `json:"remaining"`
	Duration           time.Duration `json:"duration"`
	FinishedAt         time.Time     `json:"finished_at"`
}

// CompactSettledStreams does nothing: the in-process journal is never stored,
// so there is nothing to compact.
func (s *Store) CompactSettledStreams(context.Context, StreamCompactionPolicy) (StreamCompactionPass, error) {
	return StreamCompactionPass{FinishedAt: time.Now().UTC()}, nil
}

// JournalFootprint reports the in-process journal.
type JournalFootprint struct {
	Frames int64 `json:"frames"`
}

func (s *Store) ReadJournalFootprint(context.Context) (JournalFootprint, error) {
	return JournalFootprint{Frames: frameCount()}, nil
}
