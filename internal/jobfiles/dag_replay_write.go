package jobfiles

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
)

func (s *Store) createDAGReplayAtStamp(ctx context.Context, stamp RetainedStamp, job Job, slot *DAGReplayBegin) (created, attempted bool, err error) {
	if err = validateEnvelopeWrite(job); err != nil {
		return
	}
	finish, err := s.beginUse()
	if err != nil {
		return false, false, err
	}
	defer finish()
	s.mu.Lock()
	defer func() {
		if attempted && !created {
			s.active = nil
		}
		s.mu.Unlock()
		if attempted {
			s.changed(DAGReplayKind)
		}
	}()
	if err = ctx.Err(); err != nil {
		return
	}
	if stamp.Epoch == "" || stamp.Epoch != s.retainedEpoch || stamp.Revision != s.retainedRevision {
		return false, false, ErrRetainedChanged
	}
	if err = s.checkEnvelopeAdmissionLocked(job.ID); err != nil {
		return
	}
	if _, retired := s.retired[job.ID]; retired {
		return false, false, ErrDAGReplayUnconfirmed
	}
	var home string
	home, err = s.uniqueLocked(job.ID, ".json")
	if err != nil {
		return
	}
	if home != "" {
		return false, false, ErrRetainedChanged
	}
	if err = s.rejectOrphanSidecarsLocked(job.ID); err != nil {
		return
	}
	if err = ctx.Err(); err != nil {
		return
	}
	s.noteFinalizationMutationLocked(job.ID)
	s.noteRetainedChangeLocked(job.ID)
	s.inventoryVersion++
	slot.Attempted, attempted = true, true
	if err = s.writeEnvelopeLocked(Folder, job); err != nil {
		return false, true, fmt.Errorf("%w: intent write for %s", ErrDAGReplayUnconfirmed, job.ID)
	}
	if s.active != nil {
		s.active[job.ID] = cloneJob(job)
	}
	s.completeEnvelopeWriteLocked(job.ID)
	slot.Created, created = true, true
	return
}

// CompleteDAGReplay settles only the exact original intent. The completion
// slot is published before I/O; an error or panic after that point must be
// reconciled against that exact attempted envelope, never by rerunning an effect.
func (s *Store) CompleteDAGReplay(ctx context.Context, expected Job, result DAGReplayResult, slot *DAGReplayCompletion) (err error) {
	if ctx == nil || slot == nil {
		return errors.New("DAG replay completion requires a context and owner slot")
	}
	*slot = DAGReplayCompletion{}
	r, err := validateDAGReplayRecord(expected)
	if err != nil || r.Phase != "intent" {
		return ErrDAGReplayUnconfirmed
	}
	if r.Generation == ^uint64(0) {
		return ErrDAGReplayUnconfirmed
	}
	r.Generation++
	if len(result.CanonicalResult) == 0 || len(result.CanonicalResult) > 16<<10 || !json.Valid(result.CanonicalResult) {
		return errors.New("DAG replay result exceeds its canonical bounds")
	}
	r.Phase = "result"
	if result.Refused {
		r.Phase = "refusal"
	}
	r.CanonicalResult = bytes.Clone(result.CanonicalResult)
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	next := cloneJob(expected)
	next.Body, next.State = body, StateDone
	next, err = prepareDAGReplayReplacement(next)
	if err != nil {
		return err
	}
	return s.replaceDAGReplay(ctx, expected, next, slot)
}

// The filestore indents raw JSON while writing. Freeze exactly the envelope
// readback will produce before exposing it as an attempted CAS preimage.
func prepareDAGReplayReplacement(job Job) (Job, error) {
	job = PrepareActiveReplacement(job)
	raw, err := json.MarshalIndent(job, "", "  ")
	if err != nil {
		return Job{}, err
	}
	var normalized Job
	if err = json.Unmarshal(raw, &normalized); err != nil {
		return Job{}, err
	}
	return normalized, nil
}

// replaceDAGReplay compares and replaces the exact preimage. It publishes the
// attempted envelope before I/O, retaining uncertainty through panic/error.
func (s *Store) replaceDAGReplay(ctx context.Context, expected, next Job, slot *DAGReplayCompletion) (err error) {
	if err = validateEnvelopeWrite(next); err != nil {
		return err
	}
	finish, err := s.beginUse()
	if err != nil {
		return err
	}
	defer finish()
	s.mu.Lock()
	defer func() {
		if slot.Attempted.ID != "" && !slot.Committed {
			s.active = nil
		}
		s.mu.Unlock()
		if slot.Attempted.ID != "" {
			s.changed(DAGReplayKind)
		}
	}()
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = s.checkEnvelopeAdmissionLocked(expected.ID); err != nil {
		return err
	}
	current, home, err := s.readRetainedLocked(expected.ID)
	if err != nil {
		return err
	}
	if home != Folder || !reflect.DeepEqual(current, expected) {
		return ErrFinalizationChanged
	}
	s.noteFinalizationMutationLocked(expected.ID)
	s.noteRetainedChangeLocked(expected.ID)
	s.inventoryVersion++
	slot.Attempted = cloneJob(next)
	if err = s.writeEnvelopeLocked(home, next); err != nil {
		return fmt.Errorf("%w: result write for %s", ErrDAGReplayUnconfirmed, expected.ID)
	}
	if s.active != nil {
		s.active[next.ID] = cloneJob(next)
	}
	s.completeEnvelopeWriteLocked(next.ID)
	slot.Committed = true
	return nil
}

// ReconcileDAGReplayWrite confirms only the root-owned original attempt for
// this exact command. Missing marker, absent bytes, mismatch, and busy state
// are not proof of nonexecution and never authorize a new effect.
func (s *Store) ReconcileDAGReplayWrite(ctx context.Context, req DAGReplayRequest) error {
	if ctx == nil {
		return errors.New("DAG replay reconciliation requires a context")
	}
	if err := validateDAGReplayRequest(req); err != nil {
		return err
	}
	claim, attempted, archived, err := s.ClaimUncertainWrite(dagReplayID(req.PrincipalID, req.CommandID))
	if err != nil {
		if errors.Is(err, ErrNoUncertainWrite) {
			return ErrDAGReplayUnconfirmed
		}
		return err
	}
	defer claim.Close()
	r, err := validateDAGReplayRecord(attempted)
	if err != nil || archived || r.PrincipalID != req.PrincipalID || r.CommandID != req.CommandID || r.Operation != req.Operation || !bytes.Equal(r.CanonicalRequest, req.CanonicalRequest) {
		return ErrDAGReplayUnconfirmed
	}
	if err = claim.Sync(ctx, s); err != nil {
		return err
	}
	guard, err := claim.TryCommit(ctx)
	if err != nil {
		return err
	}
	defer guard.Release()
	cleanup, err := guard.Resolve()
	guard.Release()
	if err != nil {
		return err
	}
	if cleanup != nil {
		cleanup()
	}
	return nil
}
