package heartbeatruntime

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
)

const (
	transcriptReadWarnFailures = 3
	transcriptReadWarnAfter    = 30 * time.Second
)

type transcriptReadEpisode struct {
	started  time.Time
	failures int
	warned   bool
}

type transcriptReadReporter struct {
	mu       sync.Mutex
	episodes map[string]*transcriptReadEpisode
}

func (s *Service) transcriptReadFailed(occurrenceID string, err error) {
	cause := "transcript_read_failed"
	phase := conversation.HistoricalTranscriptWakeFailurePhase(err)
	if errors.Is(err, context.DeadlineExceeded) {
		cause = "read_deadline"
	}
	s.transcriptRead.failed(s.Logger, occurrenceID, cause, phase, err.Error())
}

func (r *transcriptReadReporter) failed(log *slog.Logger, key, cause, phase, detail string) {
	r.failedAt(log, key, cause, phase, detail, time.Now())
}

func (r *transcriptReadReporter) failedAt(log *slog.Logger, key, cause, phase, detail string, now time.Time) {
	r.mu.Lock()
	if r.episodes == nil {
		r.episodes = make(map[string]*transcriptReadEpisode)
	}
	ep := r.episodes[key]
	if ep == nil {
		ep = &transcriptReadEpisode{started: now}
		r.episodes[key] = ep
	}
	ep.failures++
	warn := !ep.warned && (ep.failures >= transcriptReadWarnFailures || now.Sub(ep.started) >= transcriptReadWarnAfter)
	if warn {
		ep.warned = true
	}
	failures, warned := ep.failures, ep.warned
	r.mu.Unlock()

	level := slog.LevelDebug
	if warn {
		level = slog.LevelWarn
	}
	log.Log(context.Background(), level, "heartbeat.transcript_read_failed", "module", "heartbeat", "occurrence_id", key,
		"cause", cause, "phase", phase, "error", detail, "failures", failures,
		"persistent", warned, "effect", "occurrence stays unresolved; retried on a backoff")
}

func (r *transcriptReadReporter) recovered(log *slog.Logger, key string) {
	r.mu.Lock()
	ep := r.episodes[key]
	delete(r.episodes, key)
	r.mu.Unlock()
	if ep == nil || !ep.warned {
		return
	}
	log.Info("heartbeat.transcript_read_recovered", "module", "heartbeat", "occurrence_id", key,
		"receipt", true, "recovered", true, "failures", ep.failures)
}
