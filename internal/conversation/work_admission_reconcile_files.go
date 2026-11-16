package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// reconcileDispatchAdmission completes one entered work admission. The caller
// owns the exact pending request and transferred command claim; it must not
// hold the work, choice, accepted-work or lifecycle locks while calling.
func (s *Store) reconcileDispatchAdmission(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted, frozenWork *seam.WorkDispatchCommand) error {
	if s == nil || s.homes == nil || frozenWork == nil || cmd.Origin == nil || cmd.Origin.Kind != "work" || cmd.Origin.Work == nil {
		return journalError(seam.CodeRouteUnavailable, "work_reconcile_identity", "The original work admission is unavailable.")
	}
	work := cmd.Origin.Work
	if frozenWork.CommandID != cmd.CommandID || frozenWork.WorkOriginID != work.WorkOriginID || frozenWork.Target.ConversationID != cmd.ConversationID || accepted.OperationID == "" || accepted.CommandID != cmd.CommandID {
		return admissionConflict("work_reconcile_identity", "The original work admission identity changed.")
	}
	claim, err := requireWorkCommandClaim(ctx, *frozenWork, work.Producer)
	if err != nil || claim.EffectState(accepted.OperationID) != "possible_effect" {
		return journalError(seam.CodeRouteUnavailable, "work_reconcile_claim", "The exact original command owner cannot be verified.")
	}
	ctx, flush := stateNotificationScope(ctx)
	defer flush()
	// This order preserves goal coverage and archive's choice-before-lifecycle
	// ordering. Notifications run only after all three owners are released.
	ownerCtx, cancelOwnerWait := context.WithTimeout(ctx, time.Second)
	defer cancelOwnerWait()
	unlockAccepted, err := acquireWorkResumeCoverage(ownerCtx, cmd.ConversationID)
	if err != nil {
		return err
	}
	defer unlockAccepted()
	if err = ctx.Err(); err != nil {
		return err
	}
	releaseChoice, err := acquireChoiceTransaction(ownerCtx, cmd.ConversationID)
	if err != nil {
		return err
	}
	defer releaseChoice()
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
		return journalError(seam.CodeRouteUnavailable, "work_reconcile_home", "The original conversation home is unavailable or changed.")
	}
	accepted.Delivery = nil
	accepted.Input = &cmd.Input
	accepted.InboxItems = cmd.InboxBatch
	acceptedJSON, err := json.Marshal(accepted)
	if err != nil || len(acceptedJSON) > maxJournalPayload {
		return journalError(seam.CodeProtocolUnqualified, "work_reconcile_payload", "The original acceptance cannot be qualified.")
	}
	if err = qualifyWorkResumeIntent(cmd, accepted, acceptedJSON); err != nil {
		return err
	}
	current, err := readCoordinate(ctx, cmd.ConversationID)
	if err != nil {
		return err
	}
	if current.ConversationID != cmd.ConversationID || current.StandingAgentID != cmd.StandingAgentID || current.HeadID != cmd.ConversationHeadID || current.Generation != cmd.ExpectedConversationGeneration {
		return journalError(seam.CodeGenerationStale, "work_reconcile_head_changed", "The original work admission no longer matches the current conversation head; inspect it before continuing.")
	}
	if err = ensureActiveWorkResumeTranscript(ctx, files, cmd, accepted, acceptedJSON, *frozenWork); err != nil {
		return err
	}
	if _, err = files.AppendWorkAdmission(ctx, string(cmd.ConversationID), string(accepted.OperationID), int64(cmd.ExpectedConversationGeneration), acceptedJSON, *cmd.Origin, *frozenWork); err != nil {
		return err
	}
	return s.completeDispatchAdmissionWithChoice(ctx, cmd, accepted, acceptedJSON, false, true)
}

// Admission and goal coverage share this shard. Unlike sync.Mutex.Lock, the
// reconciliation waiter must be cancellable and bounded while another owner
// is stalled; the same underlying mutex still preserves the existing order.
func acquireWorkResumeCoverage(ctx context.Context, conversation seam.OpaqueID) (func(), error) {
	gate := &acceptedWorkShards[acceptedWorkShard(conversation)]
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("work reconciliation waiting for goal coverage: %w", err)
		}
		if gate.TryLock() {
			if err := ctx.Err(); err != nil {
				gate.Unlock()
				return nil, err
			}
			return gate.Unlock, nil
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("work reconciliation waiting for goal coverage: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}

func qualifyWorkResumeIntent(cmd seam.SendCommand, accepted seam.Accepted, acceptedJSON []byte) error {
	in, ok := dispatchIntentFor(string(accepted.OperationID))
	commandJSON, err := json.Marshal(cmd)
	if err != nil || !ok || !in.Active || in.CommandID != string(cmd.CommandID) || in.ConversationID != string(cmd.ConversationID) ||
		in.ExpectedHeadID != string(cmd.ConversationHeadID) || in.ExpectedGeneration != int64(cmd.ExpectedConversationGeneration) ||
		!sameTranscriptJSON(json.RawMessage(in.CommandJSON), commandJSON) || !sameTranscriptJSON(json.RawMessage(in.AcceptedJSON), acceptedJSON) ||
		cmd.Origin == nil || !reflect.DeepEqual(in.Origin, *cmd.Origin) {
		return admissionConflict("work_reconcile_owner_changed", "The original accepted operation is unavailable or changed.")
	}
	return nil
}

func ensureActiveWorkResumeTranscript(ctx context.Context, files *TranscriptFiles, cmd seam.SendCommand, accepted seam.Accepted, acceptedJSON []byte, frozen seam.WorkDispatchCommand) (err error) {
	file, path, transcriptID, info, epoch, err := openWorkReplaySnapshot(ctx, files, string(cmd.ConversationID))
	if err != nil {
		return err
	}
	defer func() { err = errorsJoinClose(err, file) }()
	active, _, err := files.path(string(cmd.ConversationID))
	if err != nil || path != active {
		return journalError(seam.CodeRouteUnavailable, "work_reconcile_archived", "The original conversation is not active; unarchive it before reconciling.")
	}
	var found bool
	err = scanReplayLines(ctx, file, info.Size(), func(fields map[string]replayJSONSpan) error {
		line, lineErr := replayLine(ctx, file, fields, string(cmd.ConversationID), transcriptID, frozen.WorkOriginID, cmd.CommandID, accepted.OperationID)
		if lineErr != nil {
			return lineErr
		}
		if line.Kind == "result" && line.OperationID == string(accepted.OperationID) {
			return admissionConflict("work_reconcile_terminal", "The original operation already has a terminal result; inspect it before continuing.")
		}
		if line.Kind != "admission" {
			return nil
		}
		var saved seam.Accepted
		if json.Unmarshal(line.Accepted, &saved) != nil || saved.CommandID == "" {
			return fmt.Errorf("work reconcile: an admission command identity is unreadable")
		}
		if line.Origin == nil || (line.Origin.Kind == "work" && line.Origin.Work == nil) {
			return fmt.Errorf("work reconcile: a legacy admission cannot be attributed safely")
		}
		if line.Origin.Work != nil && line.Origin.Work.WorkOriginID == frozen.WorkOriginID {
			if line.WorkReplay == nil {
				return fmt.Errorf("work reconcile: a legacy admission for this origin cannot be qualified")
			}
			if line.WorkReplay.Sequence == normalizedWorkSequence(frozen.Sequence) && saved.CommandID != cmd.CommandID {
				return admissionConflict("work_reconcile_origin_used", "This work sequence belongs to a different retained command.")
			}
		}
		if saved.CommandID != cmd.CommandID && line.OperationID != string(accepted.OperationID) {
			return nil
		}
		if found || saved.CommandID != cmd.CommandID || line.OperationID != string(accepted.OperationID) ||
			line.EntryID != admissionEntryID(string(cmd.ConversationID), string(accepted.OperationID)) ||
			line.ConversationGeneration != int64(cmd.ExpectedConversationGeneration) || line.Origin == nil || line.WorkReplay == nil ||
			!sameTranscriptJSON(line.Accepted, acceptedJSON) || !sameJSONValue(line.Origin, cmd.Origin) ||
			line.WorkReplay.Version != 1 || line.WorkReplay.Sequence != normalizedWorkSequence(frozen.Sequence) || !sameJSONValue(line.WorkReplay.Command, frozen) {
			return admissionConflict("work_reconcile_retained_changed", "The retained admission does not match the original work request.")
		}
		found = true
		return nil
	})
	if err != nil {
		return err
	}
	return verifyWorkReplaySnapshot(ctx, files, string(cmd.ConversationID), path, file, info, epoch)
}

func sameJSONValue(a, b any) bool {
	left, leftErr := json.Marshal(a)
	right, rightErr := json.Marshal(b)
	return leftErr == nil && rightErr == nil && sameTranscriptJSON(left, right)
}

func errorsJoinClose(err error, file *os.File) error {
	if closeErr := file.Close(); closeErr != nil {
		return errors.Join(err, fmt.Errorf("close retained transcript: %w", closeErr))
	}
	return err
}
