package jobfiles

import (
	"context"
	"encoding/json"
	"errors"
)

// ReleaseDAGReplayUnstarted is reserved for the original action owner after
// it has proven that no effect or authoritative action write was entered.
// It keeps the immutable command and its capacity reservation; an uncertain
// transition must be reconciled before a retry is claimed.
func (s *Store) ReleaseDAGReplayUnstarted(ctx context.Context, expected Job, slot *DAGReplayCompletion) error {
	return s.transitionDAGReplayUnstarted(ctx, expected, "intent", "not_started", slot)
}

// ClaimDAGReplayUnstarted atomically claims that exact no-effect record. Only
// the winner may enter the action; an old preimage or uncertainty is a hold.
func (s *Store) ClaimDAGReplayUnstarted(ctx context.Context, expected Job, slot *DAGReplayCompletion) error {
	return s.transitionDAGReplayUnstarted(ctx, expected, "not_started", "intent", slot)
}

func (s *Store) transitionDAGReplayUnstarted(ctx context.Context, expected Job, from, to string, slot *DAGReplayCompletion) error {
	if ctx == nil || slot == nil {
		return errors.New("DAG replay transition requires a context and owner slot")
	}
	*slot = DAGReplayCompletion{}
	r, err := validateDAGReplayRecord(expected)
	if err != nil || r.Phase != from {
		return ErrDAGReplayUnconfirmed
	}
	if r.Generation == ^uint64(0) {
		return ErrDAGReplayUnconfirmed
	}
	r.Generation++
	r.Phase = to
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	next := cloneJob(expected)
	next.Body = body
	next, err = prepareDAGReplayReplacement(next)
	if err != nil {
		return err
	}
	return s.replaceDAGReplay(ctx, expected, next, slot)
}
