package conversation

import (
	"context"
	"fmt"
	"os"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A decision whose transcript write failed stays here with the producer and
// claim that made it. The next call with the same command id writes that
// decision and is answered with it; the call's own request is not compared.
type pendingWorkDecision struct {
	producer  seam.WorkProducerIdentity
	decision  seam.WorkAdmissionDecision
	claimKind string
	active    bool
}

const maxPendingWorkDecisions = 64

func (w *WorkDispatch) reconcilePendingDecision(ctx context.Context) (*seam.Accepted, error) {
	work.mu.Lock()
	pending := work.pendingDecisions[w.command.CommandID]
	if pending == nil {
		work.mu.Unlock()
		return nil, nil
	}
	// Another call is writing this decision right now; two writers would
	// append it twice and race on the claim.
	if pending.active {
		work.mu.Unlock()
		return nil, journalError(seam.CodeRouteUnavailable, "work_decision_pending", "The original work decision is still settling.")
	}
	pending.active = true
	work.mu.Unlock()
	defer func() {
		work.mu.Lock()
		if work.pendingDecisions[w.command.CommandID] == pending {
			pending.active = false
		}
		work.mu.Unlock()
	}()
	// The kept claim is resumed with the identity it was reserved under, the
	// pending decision's own command and producer.
	claim, err := resumeOwnedCommand(pending.claimKind, w.command.CommandID, workCommandReservationIdentity(pending.decision.Command, pending.producer), pending.decision.Observation.OperationID)
	if err != nil {
		return nil, typedAdmissionError(err, seam.CodeRouteUnavailable, seam.PhaseRouting, "work_decision_pending", "Gormlin could not confirm the saved decision for this work.")
	}
	completed := false
	defer func() { claim.Finish(completed) }()
	if err = w.persistWorkDecision(ctx, pending.producer, pending.decision); err != nil {
		return nil, typedAdmissionError(err, seam.CodeRouteUnavailable, seam.PhaseRouting, "work_decision_pending", "The original work decision could not be saved.")
	}
	work.mu.Lock()
	if work.pendingDecisions[w.command.CommandID] != pending {
		work.mu.Unlock()
		return nil, journalError(seam.CodeRouteUnavailable, "work_decision_owner_changed", "The original work decision owner changed.")
	}
	d := pending.decision
	work.decisions[workDecisionKey{d.WorkOriginID, d.Command.CommandID}] = d
	work.decided[d.Command.CommandID] = d.WorkOriginID
	delete(work.pendingDecisions, d.Command.CommandID)
	work.mu.Unlock()
	signalWork(WorkChangeDecision)
	claim.markCommitted()
	completed = true
	w.store.log.Info("conversation.work.pending_decision_saved", "module", "conversation", "work_origin_id", d.WorkOriginID, "command_id", d.Command.CommandID,
		"decision_id", d.DecisionID, "operation_id", d.Observation.OperationID, "conversation_id", d.Command.Target.ConversationID, "outcome", d.Outcome,
		"effect", "the decision an earlier call could not write is written now and answers this call")
	// This call, not the one that left it pending, put the decision in the
	// transcript; its caller's event says so instead of "no effect".
	seam.NoteWorkDecisionSaved(ctx, d)
	return &d.Observation, nil
}

// persistWorkDecision appends the decision to the active conversation it was
// decided for, under that conversation's lifecycle lease. It never reopens an
// archived one.
func (w *WorkDispatch) persistWorkDecision(ctx context.Context, producer seam.WorkProducerIdentity, decision seam.WorkAdmissionDecision) error {
	ctx, flush := stateNotificationScope(ctx)
	defer flush()
	files, err := w.store.archiveFiles()
	if err != nil {
		return err
	}
	conversation := string(decision.Command.Target.ConversationID)
	lease, err := w.store.homes.ConversationLifecycle().Acquire(ctx, conversation)
	if err != nil {
		return err
	}
	defer lease.Release()
	active, _, err := files.path(conversation)
	if err != nil {
		return err
	}
	if _, err := os.Stat(active); err != nil {
		return fmt.Errorf("the work conversation is not active: %w", err)
	}
	return files.appendWorkDecision(ctx, conversation, producer, decision)
}
