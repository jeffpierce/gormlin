package runartifacts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type outputTimeoutEpisode struct {
	mu   sync.Mutex
	runs map[seam.OpaqueID]*outputTimeoutState
}

type outputTimeoutState struct {
	cause       string
	started     time.Time
	consecutive int
	warned      bool
}

// noteOutputRefreshStopped records one run's output pass, not a failure for each job after its context expired.
func (s *Store) noteOutputRefreshStopped(ctx context.Context, run seam.OpaqueID, jobsNotReached int) {
	e := &s.outputTimeout
	cause := "unknown"
	if ctx.Err() != nil {
		cause = ctx.Err().Error()
	}
	e.mu.Lock()
	if e.runs == nil {
		e.runs = make(map[seam.OpaqueID]*outputTimeoutState)
	}
	state := e.runs[run]
	if state == nil || state.cause != cause {
		state = &outputTimeoutState{cause: cause, started: time.Now()}
		e.runs[run] = state
	}
	state.consecutive++
	consecutive, elapsed, warned := state.consecutive, time.Since(state.started), state.warned
	level := slog.LevelDebug
	if !warned && consecutive == 1 {
		level = slog.LevelInfo
	} else if !warned && (consecutive >= 3 || elapsed >= 30*time.Second) {
		level, state.warned = slog.LevelWarn, true
	}
	e.mu.Unlock()
	deadline := "none"
	if at, ok := ctx.Deadline(); ok {
		deadline = at.UTC().Format(time.RFC3339Nano)
	}
	s.log.Log(context.Background(), level, "run output evidence refresh pass stopped", "run_id", run, "cause", cause,
		"runs_not_reached", 0, "jobs_not_reached", jobsNotReached, "deadline", deadline,
		"consecutive_passes", consecutive, "elapsed_ms", elapsed.Milliseconds(), "retry", "next evidence sweep")
}

// recoverOutputRefresh closes a timeout episode only after a complete output pass.
func (s *Store) recoverOutputRefresh(run seam.OpaqueID) {
	e := &s.outputTimeout
	e.mu.Lock()
	state := e.runs[run]
	delete(e.runs, run)
	e.mu.Unlock()
	if state != nil {
		s.log.Info("run output evidence refresh recovered", "receipt", true, "recovered", true, "prior_passes", state.consecutive,
			"prior_cause", state.cause, "run_id", run)
	}
}

// warnOnTransition logs a degraded-evidence condition that re-observes on every
// refresh: WARN when the evidence under key first appears or changes, DEBUG
// while it repeats. The condition's own attributes identify the episode.
func (s *Store) warnOnTransition(key, message string, attrs ...any) {
	attrs = append(attrs, "effect", "run evidence may be incomplete")
	s.noted.Fail(s.log, slog.LevelWarn, key, fmt.Sprint(attrs...), message, attrs...)
}

// deferOnMove is warnOnTransition's INFO counterpart for a transcript that moved
// while it was being exported. dagcontrol's evidence refresh cycles through
// every retained run and resolves its targets afresh each pass, so a later
// refresh exports the moved coordinate; its "recovered" receipt shows that.
func (s *Store) deferOnMove(key, message string, attrs ...any) {
	attrs = append(attrs, "receipt", true, "effect", "exported by the next evidence refresh, which re-reads the moved coordinate")
	s.noted.Fail(s.log, slog.LevelInfo, key, fmt.Sprint(attrs...), message, attrs...)
}

// settleOnGone records, once per episode, evidence that cannot be exported because its conversation no longer
// exists. It is a receipt, not a degradation: no later refresh can change it.
func (s *Store) settleOnGone(key, message string, attrs ...any) {
	attrs = append(attrs, "receipt", true, "effect", "no transcript evidence for this run's deleted conversation")
	s.noted.Fail(s.log, slog.LevelInfo, key, fmt.Sprint(attrs...), message, attrs...)
}

// settleTooLarge records, once per episode, a finished run's transcript that cannot be copied because it is over the
// object size bound. Like a deleted conversation it is a receipt, not a degradation: the run is recorded with the
// transcript_too_large issue the Board shows, and no later refresh can change it.
func (s *Store) settleTooLarge(key, message string, attrs ...any) {
	attrs = append(attrs, "receipt", true, "effect", "the run's evidence names the transcript as too large to copy; the conversation itself is unchanged")
	s.noted.Fail(s.log, slog.LevelInfo, key, fmt.Sprint(attrs...), message, attrs...)
}

// settleOutput records, once per episode, a finished command job's output that cannot be copied for a reason that
// belongs to the ended job (outputUnsettled says none of its causes can change). A receipt, not a degradation.
func (s *Store) settleOutput(key, message string, attrs ...any) {
	attrs = append(attrs, "receipt", true, "effect", "the run's evidence lists this command's output as not copied; no later refresh changes that")
	s.noted.Fail(s.log, slog.LevelInfo, key, fmt.Sprint(attrs...), message, attrs...)
}

func missingConversation(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.Code == seam.CodeConversationMissing
}
