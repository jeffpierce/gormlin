package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"time"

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
// The durable claim must precede handoff. Abort records from failed claims
// are retried in the background.
type inboxClaimAttempt struct {
	id, conversation, operation seam.OpaqueID
	boundary                    seam.InboxBoundary
	sequence                    uint64
	items                       []seam.OpaqueID
	original                    []seam.InboxItem
	snapshots                   [][]byte
	steps                       []inboxClaimStep
	// aborting marks an attempt that failed before exposure and is waiting to be
	// released; the next owner that meets it releases it in memory.
	aborting  bool
	preparing bool
	ioBusy    bool
	ioPanic   bool
	// abortOwed: the claim was undone before any exposure, so each claim fact
	// that reached the transcript still needs its abort fact.
	abortOwed bool
	// ended: the claim no longer holds its items (handed on, or undone).
	ended bool
	// settling: a background writer owns the transcript record of this claim.
	settling bool
}

// inboxClaimInProgress is the one remaining answer to "this item is claimed":
// another delivery owns it right now. It is not about a record.
func inboxClaimInProgress() error {
	return journalError(seam.CodeConversationBusy, "inbox_already_claimed", "The saved message is already being delivered.")
}

func inboxClaimBatchChanged() error {
	return journalError(seam.CodeGenerationStale, "inbox_batch_changed", "Pending inputs changed; the host will gather the complete batch.")
}

func inboxRolloverHold() error {
	return admissionConflict("inbox_rollover_in_progress", "This conversation is being continued in a new one. The message moves with it and is delivered there.")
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
		return nil, inboxRolloverHold()
	}
	if f.inboxWritingLocked(conversation) {
		return nil, inboxClaimBatchChanged()
	}
	// An earlier attempt that failed is undone here, in memory, before this
	// claim looks at the items: it never blocks the next claim.
	s.releaseStuckInboxClaimsLocked(ctx, f, conversation)
	a := &inboxClaimAttempt{id: seam.NewOpaqueID(), conversation: conversation, operation: operation, boundary: boundary, sequence: sequence}
	for _, item := range items {
		r := f.inbox[item.ItemID]
		if r == nil || r.item.ConversationID != conversation {
			return nil, inboxClaimBatchChanged()
		}
		if r.mutating || r.claim != nil {
			return nil, inboxClaimInProgress()
		}
		if r.rehome != nil {
			return nil, inboxRehomeStatus(r.rehome)
		}
		if message := r.item.AgentMessage; message != nil {
			if err := checkAgentMain(message.TargetID, conversation); err != nil {
				return nil, inboxClaimBatchChanged()
			}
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
	a.steps = append(a.steps, inboxClaimStep{name: factInboxClaim,
		claim: inboxClaimFact{ClaimID: a.id, Items: a.items, Operation: operation, Boundary: boundary, Sequence: sequence},
		abort: inboxClaimFact{Phase: "claim_aborted", ClaimID: a.id, Items: a.items, Operation: operation, Boundary: boundary, Sequence: sequence}})
	mergeWake := false
	for _, id := range a.items {
		f.inbox[id].claim = a
		if w := f.wakes[id]; w != nil && w.mergeQualifier != nil {
			mergeWake = true
		}
	}
	var inputSequence int64
	if mergeWake {
		inputSequence = mergeWakeOperatorSequence(f, conversation)
	}
	started := time.Now()
	files, writeErr := settledFiles(s.transcriptFiles)
	for i := range a.steps {
		step := &a.steps[i]
		if writeErr != nil {
			break
		}
		if err := validateInboxClaimLocked(f, a); err != nil {
			s.abortInboxClaimLocked(context.WithoutCancel(ctx), f, a, "claim_items_changed")
			return nil, err
		}
		writeErr = inboxClaimIO(ctx, f, a, func() error { return files.AppendFact(ctx, string(conversation), step.name, step.claim) })
		step.claimed = writeErr == nil
		var attempted *TranscriptAppendError
		if errors.As(writeErr, &attempted) {
			step.claimErr = writeErr
		}
	}
	if writeErr != nil {
		s.log.Warn("conversation.inbox.claim_write_failed", "module", "conversation", "conversation_id", conversation,
			"operation_id", operation, "claim_id", a.id, "boundary", boundary, "item_count", len(a.items),
			"cause", writeErr.Error(), "claim_write_us", time.Since(started).Microseconds(),
			"effect", "items stay queued for the next boundary")
		s.abortInboxClaimLocked(context.WithoutCancel(ctx), f, a, "claim_write_failed")
		return nil, errors.Join(journalError(seam.CodeConversationBusy, "inbox_claim_write_failed", "The inbox is still queued. Its delivery claim could not be saved."), writeErr)
	}
	claimWriteUS := time.Since(started).Microseconds()
	if err := validateInboxClaimLocked(f, a); err != nil {
		s.abortInboxClaimLocked(context.WithoutCancel(ctx), f, a, "claim_items_changed")
		return nil, err
	}
	if mergeWake {
		if err := s.qualifyMergeWakeClaim(ctx, f, a, inputSequence); err != nil {
			s.abortInboxClaimLocked(context.WithoutCancel(ctx), f, a, "merge_wake_claim_fenced")
			return nil, err
		}
		if err := validateInboxClaimLocked(f, a); err != nil {
			s.abortInboxClaimLocked(context.WithoutCancel(ctx), f, a, "claim_items_changed")
			return nil, err
		}
	}
	s.log.Info("conversation.inbox.claim_prepared", "module", "conversation", "conversation_id", conversation,
		"operation_id", operation, "claim_id", a.id, "boundary", boundary, "sequence", sequence,
		"item_count", len(a.items), "retained_claim_facts", len(a.steps), "claim_write_us", claimWriteUS,
		"effect", "waiting for exact admission or working-turn insertion")
	return a, nil
}

func (s *Store) finishInboxClaimLocked(ctx context.Context, f *flightMemory, a *inboxClaimAttempt) {
	if a == nil {
		return
	}
	a.ended = true
	for _, id := range a.items {
		if r := f.inbox[id]; r != nil && r.claim == a {
			r.claim = nil
		}
	}
	notifyStateContext(ctx, seam.StateTopicConversationInbox, string(a.conversation), 0)
}
