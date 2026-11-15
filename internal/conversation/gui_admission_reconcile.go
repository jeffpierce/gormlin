package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReconcileInboxStartAdmission completes only the original retained GUI send.
// The message owner serializes retries and transfers the batch after this returns.
func (s *Store) ReconcileInboxStartAdmission(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted, reservation seam.MessageCommandReservation) (err error) {
	claim, ok := reservation.(*commandClaim)
	hold := inboxStartFromContext(ctx)
	if !ok || claim == nil || commandClaimFromContext(ctx) != claim || hold == nil || hold.store != s || cmd.Origin == nil || cmd.Origin.Kind != "local-gui" || cmd.Origin.Endpoint.PrincipalID == "" || accepted.CommandID != cmd.CommandID || accepted.OperationID == "" {
		return admissionConflict("gui_reconcile_identity", "The original inbox admission owner cannot be verified.")
	}
	if err = s.qualifyGUIResumeHold(ctx, cmd, accepted.OperationID, false); err != nil {
		return err
	}
	pendingCommands.Lock()
	registered := pendingCommands.entries[cmd.CommandID]
	valid := claim.id == cmd.CommandID && claim.kind == commandOwnerDispatch && claim.operation == accepted.OperationID && claim.effects && ((registered == claim && claim.uncertain) || (registered == nil && claim.committed))
	resumed := valid && registered == claim
	if resumed {
		claim.uncertain = false
	}
	pendingCommands.Unlock()
	if !valid {
		return admissionConflict("gui_reconcile_claim", "The original command reservation is unavailable or changed.")
	}
	completed := false
	if resumed {
		defer func() {
			if completed {
				claim.markCommitted()
			}
			claim.Finish(completed)
		}()
	}
	ctx, flush := stateNotificationScope(ctx)
	defer flush()
	ownerCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	unlockAccepted, err := acquireWorkResumeCoverage(ownerCtx, cmd.ConversationID)
	if err != nil {
		return err
	}
	defer unlockAccepted()
	releaseChoice, err := acquireChoiceTransaction(ownerCtx, cmd.ConversationID)
	if err != nil {
		return err
	}
	defer releaseChoice()
	if s.homes == nil {
		return fmt.Errorf("GUI reconciliation: conversation home unavailable")
	}
	lease, err := s.homes.ConversationLifecycle().Acquire(ownerCtx, string(cmd.ConversationID))
	if err != nil {
		return err
	}
	defer lease.Release()
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return err
	}
	defaultFiles, err := settledFiles()
	if err != nil || files != defaultFiles {
		return fmt.Errorf("GUI reconciliation: conversation home changed")
	}
	accepted.Delivery, accepted.Input, accepted.InboxItems = nil, &cmd.Input, cmd.InboxBatch
	acceptedJSON, err := json.Marshal(accepted)
	if err != nil || len(acceptedJSON) > maxJournalPayload {
		return fmt.Errorf("GUI reconciliation: acceptance cannot be qualified")
	}
	if err = qualifyWorkResumeIntent(cmd, accepted, acceptedJSON); err != nil {
		return err
	}
	current, err := readCoordinate(ctx, cmd.ConversationID)
	if err != nil {
		return err
	}
	if current.ConversationID != cmd.ConversationID || current.StandingAgentID != cmd.StandingAgentID || current.HeadID != cmd.ConversationHeadID || current.Generation != cmd.ExpectedConversationGeneration {
		return journalError(seam.CodeGenerationStale, "gui_reconcile_head_changed", "The original inbox admission no longer matches the conversation head.")
	}
	if err = ensureActiveGUIResumeTranscript(ctx, files, cmd, accepted, acceptedJSON); err != nil {
		return err
	}
	if _, err = files.AppendAdmission(ctx, string(cmd.ConversationID), string(accepted.OperationID), int64(cmd.ExpectedConversationGeneration), acceptedJSON, *cmd.Origin); err != nil {
		return err
	}
	if err = s.completeDispatchAdmissionWithChoice(ctx, cmd, accepted, acceptedJSON, true, true); err != nil {
		return err
	}
	if err = s.qualifyGUIResumeHold(ctx, cmd, accepted.OperationID, true); err != nil {
		return err
	}
	completed = true
	return nil
}

// The hold retains exact batch identity even after the claim has already been
// settled. Flight locking is brief; no transcript I/O or callbacks run here.
func (s *Store) qualifyGUIResumeHold(ctx context.Context, cmd seam.SendCommand, operation seam.OpaqueID, settle bool) error {
	hold := inboxStartFromContext(ctx)
	if hold == nil || hold.store != s {
		return inboxStartPending()
	}
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	if (f.inboxStartHolds[cmd.ConversationID] != hold && !hold.transferred) || hold.conversation != cmd.ConversationID || hold.command != cmd.CommandID || hold.operation != operation || !hold.entered || cmd.Origin == nil || hold.principal != cmd.Origin.Endpoint.PrincipalID || !reflect.DeepEqual(hold.items, cmd.InboxItems) {
		return inboxStartPending()
	}
	var attempt *inboxClaimAttempt
	claimed, cleared := false, false
	if len(hold.snapshots) != len(hold.items) {
		return inboxStartPending()
	}
	for i, id := range hold.items {
		r := f.inbox[id]
		if r == nil || (!hold.transferred && r.start != hold) || (hold.transferred && r.start != nil) || r.item.State != seam.InboxStatePreparing || r.item.OperationID != operation {
			return inboxStartPending()
		}
		var original inboxRecordSnapshot
		if json.Unmarshal(hold.snapshots[i], &original) != nil || original.Item.State != seam.InboxStatePending || r.item.Revision != original.Item.Revision+1 || r.item.Boundary != "next_turn" || r.item.Sequence != 0 {
			return inboxStartPending()
		}
		current := snapshotInboxRecord(r)
		current.Item.State, current.Item.OperationID, current.Item.Boundary, current.Item.Sequence, current.Item.Revision = original.Item.State, original.Item.OperationID, original.Item.Boundary, original.Item.Sequence, original.Item.Revision
		encoded, err := json.Marshal(current)
		if err != nil || !sameTranscriptJSON(encoded, hold.snapshots[i]) {
			return inboxStartPending()
		}
		if r.claim == nil {
			cleared = true
			continue
		}
		claimed = true
		if attempt != nil && attempt != r.claim {
			return inboxStartPending()
		}
		attempt = r.claim
	}
	if claimed && cleared {
		return inboxStartPending()
	}
	if attempt != nil && (attempt.operation != operation || attempt.conversation != cmd.ConversationID || attempt.boundary != "next_turn" || !attempt.preparing || attempt.ioBusy || attempt.ioPanic || !reflect.DeepEqual(attempt.items, hold.items)) {
		return inboxStartPending()
	}
	if settle && attempt != nil {
		s.finishInboxClaimLocked(ctx, f, attempt)
	}
	return nil
}
