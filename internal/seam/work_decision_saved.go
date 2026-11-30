package seam

import (
	"context"
	"sync"
)

// WorkDecisionSaves is what a work send's owner learns when a call it makes
// finishes saving a work decision an earlier call left pending: the decision
// is now in the transcript, so the call that saved it had an effect even
// though it replays the earlier observation.
type WorkDecisionSaves struct {
	mu    sync.Mutex
	saved []WorkAdmissionDecision
}

type workDecisionSavesKey struct{}

// WithWorkDecisionSaves returns ctx carrying a fresh WorkDecisionSaves.
func WithWorkDecisionSaves(ctx context.Context) (context.Context, *WorkDecisionSaves) {
	saves := &WorkDecisionSaves{}
	return context.WithValue(ctx, workDecisionSavesKey{}, saves), saves
}

// NoteWorkDecisionSaved records d on the WorkDecisionSaves ctx carries, if
// any. Call it only after the decision is committed.
func NoteWorkDecisionSaved(ctx context.Context, d WorkAdmissionDecision) {
	saves, _ := ctx.Value(workDecisionSavesKey{}).(*WorkDecisionSaves)
	if saves == nil {
		return
	}
	saves.mu.Lock()
	saves.saved = append(saves.saved, d)
	saves.mu.Unlock()
}

// WorkDecisionSavesFrom returns the WorkDecisionSaves ctx carries, or nil.
func WorkDecisionSavesFrom(ctx context.Context) *WorkDecisionSaves {
	saves, _ := ctx.Value(workDecisionSavesKey{}).(*WorkDecisionSaves)
	return saves
}

// SavedFor returns the decision saved for operationID, if one was.
func (s *WorkDecisionSaves) SavedFor(operationID OpaqueID) (WorkAdmissionDecision, bool) {
	if s == nil || operationID == "" {
		return WorkAdmissionDecision{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.saved) - 1; i >= 0; i-- {
		if s.saved[i].Observation.OperationID == operationID {
			return s.saved[i], true
		}
	}
	return WorkAdmissionDecision{}, false
}
