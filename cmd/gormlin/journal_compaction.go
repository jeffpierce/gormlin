package main

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
)

const (
	// The first pass waits for startup and hydration to settle.
	journalCompactionFirstDelay = 45 * time.Second
	journalCompactionInterval   = 10 * time.Minute
	// A backlog (an old profile's first run) is worked down in short steps.
	journalCompactionCatchUp = 5 * time.Second
	// A finished turn keeps every frame this long, for pages catching up.
	journalCompactionSettledFor = 10 * time.Minute
	journalCompactionOperations = 100
)

// journalCompactionState is the latest pass, for host diagnostics.
type journalCompactionState struct {
	mu       sync.RWMutex
	last     *conversation.StreamCompactionPass
	lastErr  string
	totals   conversation.StreamCompactionPass
	nextPass time.Time
}

var journalCompaction = &journalCompactionState{}

func (s *journalCompactionState) snapshot() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := map[string]any{"settled_for": journalCompactionSettledFor.String(), "interval": journalCompactionInterval.String(),
		"session_totals": s.totals}
	if s.last != nil {
		out["last_pass"] = *s.last
	}
	if s.lastErr != "" {
		out["last_error"] = s.lastErr
	}
	if !s.nextPass.IsZero() {
		out["next_pass_at"] = s.nextPass
	}
	return out
}

func (s *journalCompactionState) record(pass conversation.StreamCompactionPass, err error, next time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.last, s.nextPass = &pass, next
	s.lastErr = ""
	if err != nil {
		s.lastErr = err.Error()
	}
	s.totals.Operations += pass.Operations
	s.totals.Frames += pass.Frames
	s.totals.PayloadBytes += pass.PayloadBytes
	s.totals.Deliveries += pass.Deliveries
	s.totals.DetachedDeliveries += pass.DetachedDeliveries
}

// startJournalCompaction keeps the stream-delta journal bounded for the life
// of the host. The returned stop is idempotent and waits for an in-flight
// operation transaction, so it must run before the ledger closes.
func startJournalCompaction(ctx context.Context, store *conversation.Store, log *slog.Logger) func() {
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		timer := time.NewTimer(journalCompactionFirstDelay)
		defer timer.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-timer.C:
			}
			pass, err := store.CompactSettledStreams(runCtx, conversation.StreamCompactionPolicy{
				SettledFor: journalCompactionSettledFor, MaxOperations: journalCompactionOperations})
			if runCtx.Err() != nil {
				return
			}
			next := journalCompactionInterval
			if err == nil && pass.Remaining {
				next = journalCompactionCatchUp
			}
			journalCompaction.record(pass, err, time.Now().Add(next).UTC())
			switch {
			case err != nil:
				// Degradation: the journal keeps growing until a later pass
				// succeeds. Nothing already compacted is affected.
				log.Warn("ledger journal compaction failed", "module", "conversation", "receipt", true,
					"error_type", fmt.Sprintf("%T", err), "cause", err.Error(),
					"operations", pass.Operations, "frames_removed", pass.Frames, "retry_in", next.String())
			case pass.Operations > 0 || pass.DetachedDeliveries > 0:
				log.Info("ledger journal compaction receipt", "module", "conversation", "receipt", true,
					"operations", pass.Operations, "frames_removed", pass.Frames, "payload_bytes_removed", pass.PayloadBytes,
					"deliveries_removed", pass.Deliveries, "detached_deliveries_removed", pass.DetachedDeliveries,
					"held_for_discord", pass.HeldForDiscord, "remaining", pass.Remaining, "duration_ms", pass.Duration.Milliseconds())
			default:
				log.Debug("ledger journal compaction idle", "module", "conversation", "held_for_discord", pass.HeldForDiscord,
					"duration_ms", pass.Duration.Milliseconds())
			}
			timer.Reset(next)
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { cancel(); <-done }) }
}
