package jobfiles

import (
	"errors"
	"fmt"
	"strings"
)

var ErrKindOwnerRequired = errors.New("job kind requires its exact live owner operation; retry through its owner")

// authorizeKindMutationLocked runs under root.mu, before an attempt is
// installed or any file mutation starts. Generic calls pass nil. An owned
// call also requires its exact wrapper-bound pre-effect handoff to be live.
func (s *Store) authorizeKindMutationLocked(kind, id string, op *KindOperation) error {
	if kind == DAGReplayKind {
		return ErrKindOwnerRequired
	}
	_, protected := s.kindFences[kind]
	if op == nil {
		if protected {
			return ErrKindOwnerRequired
		}
		return nil
	}
	if op.root != s.rootAuthority || op.key.kind != kind || op.key.id != id || op.closed || s.kindOperations[op.key] != op || op.handoff == nil || op.handoff.store != s {
		return ErrKindOwnerRequired
	}
	h := op.handoff
	if !h.mu.TryLock() {
		return ErrFinalizationBusy
	}
	defer h.mu.Unlock()
	if h.closed || h.transferred || h.ready {
		return ErrKindOwnerRequired
	}
	return nil
}

// ID-only mutation paths must qualify the retained envelope when any kind is
// protected. Unknown or unreadable identity cannot be treated as unprotected.
func (s *Store) authorizeIDMutationLocked(id string) error {
	// Replay facts are never modified as sidecars or generic lifecycle records.
	// Reserve the deterministic replay namespace even if no other kind fence
	// is active; an absent envelope is not permission to remove its evidence.
	if strings.HasPrefix(id, "drc_") {
		job, _, err := s.readRetainedLocked(id, DAGReplayKind)
		if err != nil {
			return fmt.Errorf("job %s kind cannot be verified before mutation: %w", id, err)
		}
		if job.Kind == DAGReplayKind {
			return ErrKindOwnerRequired
		}
	}
	if len(s.kindFences) == 0 {
		return nil
	}
	job, _, err := s.readRetainedLocked(id, s.kindHintLocked(id))
	if err != nil {
		return fmt.Errorf("job %s kind cannot be verified before mutation: %w", id, err)
	}
	return s.authorizeKindMutationLocked(job.Kind, id, nil)
}
