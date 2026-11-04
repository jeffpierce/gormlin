package goals

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ErrContinuationInactive means an explicit lifecycle change superseded an
// automatic intent before it reached the shared inbox. No work was admitted.
var ErrContinuationInactive = errors.New("goal is no longer active")

// Store is the goals authority. A goal's durable state is its job file; the
// operation-level state below (snapshots, selections, inbox bindings) is
// process memory that ends with the process, guarded by mu together with
// every goal file write.
type Store struct {
	homes    *homes.Homes
	resolver seam.GoalTargetResolver
	log      *slog.Logger

	mu      sync.Mutex
	started time.Time
	ops     opMemory
}

func NewStore(l *homes.Homes, resolver seam.GoalTargetResolver, log *slog.Logger) *Store {
	if log == nil {
		log = slog.Default()
	}
	return &Store{homes: l, resolver: resolver, log: log, started: time.Now().UTC(), ops: newOpMemory()}
}

func (s *Store) ReadGoal(ctx context.Context, q seam.GoalReadQuery) (seam.GoalReadReply, error) {
	if s == nil || s.homes == nil {
		return seam.GoalReadReply{}, fmt.Errorf("goals: authority unavailable")
	}
	if q.GoalID == "" && q.StandingAgentID == "" {
		return seam.GoalReadReply{}, fmt.Errorf("goals: goal or standing-agent scope required")
	}
	return s.readGoalPage(ctx, q)
}

func (s *Store) logApply(receipt seam.GoalReceipt, outcome string, cause error) {
	if s == nil || s.log == nil {
		return
	}
	attrs := []any{"module", "goals", "applied", outcome == "applied", "goal_id", receipt.GoalID,
		"goal_revision", receipt.Revision, "command_id", receipt.CommandID, "action", receipt.Action,
		"state", receipt.State, "outcome", outcome}
	if cause != nil {
		attrs = append(attrs, "cause_type", fmt.Sprintf("%T", cause))
		// Goal errors contain structural/runtime causes, never the objective or
		// arbitrary supplied progress text.
		attrs = append(attrs, "cause", cause.Error())
		if isRefusal(cause) {
			// The caller's command was refused and the reason went back to
			// the caller; this is not a host fault.
			s.log.Info("goal command observed", append(attrs, "refusal", true, "receipt", true)...)
			return
		}
		s.log.Warn("goal command observed", attrs...)
		return
	}
	s.log.Info("goal command observed", attrs...)
}

func (s *Store) logEvent(message string, attrs ...any) {
	if s == nil || s.log == nil {
		return
	}
	base := []any{"module", "goals"}
	s.log.Info(message, append(base, attrs...)...)
}

var _ seam.GoalAuthority = (*Store)(nil)
