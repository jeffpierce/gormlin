package runartifacts

import (
	"errors"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// warnOnTransition logs a degraded-evidence condition that re-observes on every
// refresh: WARN when the evidence under key first appears or changes, DEBUG
// while it repeats. The condition's own attributes identify the episode.
func (s *Store) warnOnTransition(key, message string, attrs ...any) {
	attrs = append(attrs, "effect", "run evidence may be incomplete")
	s.noted.Fail(s.log, slog.LevelWarn, key, fmt.Sprint(attrs...), message, attrs...)
}

// deferOnMove records a transcript that moved while it was being exported.
// The next evidence refresh resolves the target again; keep this transient condition at DEBUG.
func (s *Store) deferOnMove(key, message string, attrs ...any) {
	attrs = append(attrs, "receipt", true, "effect", "exported by the next evidence refresh, which re-reads the moved coordinate", "key", key)
	s.log.Debug(message, attrs...)
}

// settleOnGone records that evidence cannot be exported because its conversation no longer exists.
// The Board retains the issue, so the supporting log record stays at DEBUG.
func (s *Store) settleOnGone(key, message string, attrs ...any) {
	attrs = append(attrs, "receipt", true, "effect", "no transcript evidence for this run's deleted conversation", "key", key)
	s.log.Debug(message, attrs...)
}

// settleTooLarge records a finished run's transcript that cannot be copied because it exceeds the object size bound.
// The Board retains the transcript_too_large issue, so the supporting log record stays at DEBUG.
func (s *Store) settleTooLarge(key, message string, attrs ...any) {
	attrs = append(attrs, "receipt", true, "effect", "the run's evidence names the transcript as too large to copy; the conversation itself is unchanged", "key", key)
	s.log.Debug(message, attrs...)
}

// settleOutput records a finished command job's output that cannot be copied for a reason belonging to the ended job.
// The run evidence retains the issue, so the supporting log record stays at DEBUG.
func (s *Store) settleOutput(key, message string, attrs ...any) {
	attrs = append(attrs, "receipt", true, "effect", "the run's evidence lists this command's output as not copied; no later refresh changes that", "key", key)
	s.log.Debug(message, attrs...)
}

func missingConversation(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.Code == seam.CodeConversationMissing
}
