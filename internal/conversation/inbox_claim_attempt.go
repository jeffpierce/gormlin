package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type inboxClaimStep struct {
	name               string
	claim, abort       any
	claimed, aborted   bool
	claimErr, abortErr error
}

// A process-local pre-exposure transaction. A next-turn claim stays attached
// while admission is decided; a tool-round claim ends at working-turn insert.
type inboxClaimAttempt struct {
	id, conversation, operation seam.OpaqueID
	boundary                    seam.InboxBoundary
	sequence                    uint64
	items                       []seam.OpaqueID
	original                    []seam.InboxItem
	snapshots                   [][]byte
	steps                       []inboxClaimStep
	aborting                    bool
	preparing                   bool
	ioBusy                      bool
	ioPanic                     bool
}

func inboxClaimRecoveryPending() error {
	return journalError(seam.CodeConversationBusy, "inbox_claim_recovery_pending", "A saved message delivery is being reconciled. Retry after its outcome is known.")
}

func inboxClaimOutcomeUnknown() error {
	return journalError(seam.CodeConversationBusy, "inbox_claim_io_unknown", "The saved delivery outcome is unknown. Review the message before retrying.")
}

func inboxClaimStatus(a *inboxClaimAttempt) error {
	if a != nil && a.ioPanic {
		return inboxClaimOutcomeUnknown()
	}
	return inboxClaimRecoveryPending()
}

// Caller holds f.mu and an outer notification scope.
func (s *Store) beginInboxClaimLocked(ctx context.Context, f *flightMemory, items []seam.InboxItem, operation seam.OpaqueID, boundary seam.InboxBoundary, sequence uint64) (*inboxClaimAttempt, error) {
	if len(items) == 0 {
		return nil, nil
	}
	if _, ok := inboxClaimIdentity(items[0].ItemID, operation, "claim", boundary, sequence); !ok {
		return nil, admissionProtocol("inbox_claim_identity", "The message claim is missing its exact operation or boundary.")
	}
	conversation := items[0].ConversationID
	if f.rolloverFences[conversation] != "" {
		return nil, inboxClaimRecoveryPending()
	}
	a := &inboxClaimAttempt{id: seam.NewOpaqueID(), conversation: conversation, operation: operation, boundary: boundary, sequence: sequence}
	for _, item := range items {
		r := f.inbox[item.ItemID]
		if r == nil || r.item.ConversationID != conversation || r.claim != nil || r.rehome != nil ||
			(r.start != nil && (ownInboxStartLocked(ctx, f, conversation) != r.start || r.start.operation != operation)) {
			return nil, inboxClaimRecoveryPending()
		}
		a.items = append(a.items, item.ItemID)
		a.original = append(a.original, item)
		snapshot, err := json.Marshal(snapshotInboxRecord(r))
		if err != nil {
			return nil, err
		}
		a.snapshots = append(a.snapshots, snapshot)
	}
	for _, item := range items {
		if item.Origin == "goal" {
			a.steps = append(a.steps, inboxClaimStep{name: goalWakeFactName,
				claim: goalWakeFact{Phase: "claim", ItemID: item.ItemID, Operation: operation, Boundary: boundary, Sequence: sequence, ClaimID: a.id},
				abort: goalWakeFact{Phase: "claim_aborted", ItemID: item.ItemID, Operation: operation, Boundary: boundary, Sequence: sequence, ClaimID: a.id}})
		}
	}
	for _, item := range items {
		if item.Origin == "job" {
			a.steps = append(a.steps, inboxClaimStep{name: jobResultWakeFact,
				claim: jobWakeFact{Phase: "claimed", ItemID: item.ItemID, OperationID: operation, Boundary: boundary, Sequence: sequence, ClaimID: a.id},
				abort: jobWakeFact{Phase: "claim_aborted", ItemID: item.ItemID, OperationID: operation, Boundary: boundary, Sequence: sequence, ClaimID: a.id}})
		}
	}
	for _, id := range a.items {
		f.inbox[id].claim = a
	}
	files, err := settledFiles(s.transcriptFiles)
	if err == nil {
		for i := range a.steps {
			step := &a.steps[i]
			if err = validateInboxClaimLocked(f, a); err != nil {
				break
			}
			err = inboxClaimIO(ctx, f, a, func() error { return files.AppendFact(ctx, string(conversation), step.name, step.claim) })
			if err != nil {
				var attempted *TranscriptAppendError
				if errors.As(err, &attempted) {
					step.claimErr = err
				}
				break
			}
			step.claimed = true
			if err = validateInboxClaimLocked(f, a); err != nil {
				break
			}
		}
	}
	if err == nil {
		s.log.Info("conversation.inbox.claim_prepared", "module", "conversation", "conversation_id", conversation,
			"operation_id", operation, "claim_id", a.id, "boundary", boundary, "sequence", sequence,
			"item_count", len(a.items), "retained_claim_facts", len(a.steps), "effect", "waiting for exact admission or working-turn insertion")
		return a, nil
	}
	a.aborting = true
	s.log.Warn("conversation.inbox.claim_incomplete", "module", "conversation", "conversation_id", conversation, "operation_id", operation, "claim_id", a.id, "boundary", boundary, "cause", err.Error(), "effect", "input remains held while the pre-exposure claim is reconciled")
	if recoveryErr := s.abortInboxClaimLocked(context.WithoutCancel(ctx), f, a); recoveryErr != nil {
		notifyStateContext(ctx, seam.StateTopicConversationInbox, string(conversation), 0)
		return nil, errors.Join(inboxClaimRecoveryPending(), err, recoveryErr)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return nil, errors.Join(inboxClaimRecoveryPending(), err)
}

func (s *Store) abortInboxClaimLocked(ctx context.Context, f *flightMemory, a *inboxClaimAttempt) error {
	if a == nil {
		return nil
	}
	if a.ioBusy {
		return inboxClaimRecoveryPending()
	}
	if a.ioPanic {
		return inboxClaimOutcomeUnknown()
	}
	a.aborting = true
	if err := validateInboxClaimLocked(f, a); err != nil {
		return err
	}
	if !inboxClaimStillPreExposureLocked(f, a) {
		return inboxClaimRecoveryPending()
	}
	if a.preparing {
		for _, id := range a.items {
			r := f.inbox[id]
			if r == nil || r.claim != a || r.item.State != "preparing" || r.item.OperationID != a.operation {
				return inboxClaimRecoveryPending()
			}
		}
	}
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return err
	}
	for i := range a.steps {
		step := &a.steps[i]
		if step.claimErr != nil {
			var found bool
			e := inboxClaimIO(ctx, f, a, func() error {
				var err error
				found, err = reconcileTranscriptFact(ctx, string(a.conversation), step.name, step.claim, step.claimErr, files)
				return err
			})
			if e != nil {
				return fmt.Errorf("claim %s reconciliation: %w", a.id, e)
			}
			step.claimed, step.claimErr = found, nil
			if found {
				notifyActivityContext(ctx, string(a.conversation))
			}
			if err := validateInboxClaimLocked(f, a); err != nil {
				return err
			}
		}
		if !step.claimed || step.aborted {
			continue
		}
		if step.abortErr != nil {
			var found bool
			e := inboxClaimIO(ctx, f, a, func() error {
				var err error
				found, err = reconcileTranscriptFact(ctx, string(a.conversation), step.name, step.abort, step.abortErr, files)
				return err
			})
			if e != nil {
				return fmt.Errorf("claim %s abort reconciliation: %w", a.id, e)
			}
			step.abortErr, step.aborted = nil, found
			if found {
				notifyActivityContext(ctx, string(a.conversation))
			}
			if err := validateInboxClaimLocked(f, a); err != nil {
				return err
			}
		}
		if !step.aborted {
			if !inboxClaimStillPreExposureLocked(f, a) {
				return inboxClaimRecoveryPending()
			}
			err := inboxClaimIO(ctx, f, a, func() error { return files.AppendFact(ctx, string(a.conversation), step.name, step.abort) })
			if err != nil {
				var attempted *TranscriptAppendError
				if errors.As(err, &attempted) {
					step.abortErr = err
				}
				return err
			}
			step.aborted = true
			if err := validateInboxClaimLocked(f, a); err != nil {
				return err
			}
		}
	}
	if a.preparing {
		for i, id := range a.items {
			r := f.inbox[id]
			revision := r.item.Revision + 1
			r.item = a.original[i]
			r.item.Revision = revision
		}
	}
	s.finishInboxClaimLocked(ctx, f, a)
	s.log.Info("conversation.inbox.claim_aborted", "module", "conversation", "conversation_id", a.conversation, "operation_id", a.operation, "claim_id", a.id, "boundary", a.boundary, "effect", "no working turn or dispatch was exposed")
	return nil
}

func (s *Store) finishInboxClaimLocked(ctx context.Context, f *flightMemory, a *inboxClaimAttempt) {
	if a == nil {
		return
	}
	for _, id := range a.items {
		if r := f.inbox[id]; r != nil && r.claim == a {
			r.claim = nil
		}
	}
	notifyStateContext(ctx, seam.StateTopicConversationInbox, string(a.conversation), 0)
}

func (f *flightMemory) checkInboxClaimRecovery(conversation seam.OpaqueID) error {
	pending := false
	for _, r := range f.inbox {
		if r.claim != nil && r.claim.conversation == conversation {
			if r.claim.ioPanic {
				return inboxClaimOutcomeUnknown()
			}
			pending = true
		}
	}
	if pending {
		return inboxClaimRecoveryPending()
	}
	return nil
}

// Recover only pre-exposure failed attempts. It never resumes the operation.
// Caller holds f.mu and a notification scope.
func (s *Store) recoverInboxClaimsLocked(ctx context.Context, f *flightMemory, conversation seam.OpaqueID) error {
	seen := map[*inboxClaimAttempt]bool{}
	var pending []*inboxClaimAttempt
	for _, r := range f.inbox {
		a := r.claim
		if a == nil || a.conversation != conversation || seen[a] {
			continue
		}
		seen[a] = true
		pending = append(pending, a)
	}
	for _, a := range pending {
		if a.ioPanic {
			return inboxClaimOutcomeUnknown()
		}
	}
	for _, a := range pending {
		if a.ioBusy {
			return inboxClaimRecoveryPending()
		}
		if !a.aborting {
			return inboxClaimRecoveryPending()
		}
		if err := s.abortInboxClaimLocked(ctx, f, a); err != nil {
			return errors.Join(inboxClaimRecoveryPending(), err)
		}
	}
	return nil
}
