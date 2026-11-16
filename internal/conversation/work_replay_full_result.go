package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// readRetainedWorkFullResult returns the original provider result only after
// its frozen work admission, producer and committed child lineage qualify.
// The epoch is an in-process snapshot token, not proof of deleted history.
func (s *Store) readRetainedWorkFullResult(ctx context.Context, producer *WorkProducer, expected seam.WorkDispatchCommand, operation, receipt seam.OpaqueID) (seam.Result, uint64, error) {
	var zero seam.Result
	if err := producer.validFor(s); err != nil {
		return zero, 0, err
	}
	if expected.CommandID == "" || expected.WorkOriginID == "" || operation == "" || receipt == "" {
		return zero, 0, fmt.Errorf("work result: exact command, origin, operation and receipt are required")
	}
	origin, err := loadOriginForIdentity(ctx, producer.identity, expected.WorkOriginID)
	if err != nil {
		return zero, 0, err
	}
	if origin.kind != "child" || origin.target.ConversationID == "" || origin.target.StandingAgentID == "" {
		return zero, 0, fmt.Errorf("work result: original child identity is unavailable")
	}
	occurrence, version, err := s.scanRetainedWorkCommand(ctx, expected.CommandID)
	if err != nil {
		return zero, 0, err
	}
	entry := occurrence.Admission
	if !occurrence.Found || occurrence.Legacy || entry == nil || occurrence.Decision != nil || entry.Legacy || entry.Result == nil || entry.Origin.Work == nil || entry.Origin.Work.OriginKind != "child" {
		return zero, 0, fmt.Errorf("work result: exact retained admission and terminal result are unavailable")
	}
	want, wantErr := json.Marshal(expected)
	actual, actualErr := json.Marshal(entry.Command)
	if wantErr != nil || actualErr != nil || string(want) != string(actual) || entry.Origin.Work.Producer != producer.identity || entry.Origin.Work.WorkOriginID != expected.WorkOriginID || entry.Origin.Work.OriginOperationID != origin.operationID || entry.Accepted.OperationID != operation || entry.Accepted.ReceiptID != receipt || entry.Sequence != normalizedWorkSequence(expected.Sequence) {
		return zero, 0, admissionConflict("work_result_identity", "The retained work result belongs to a different request or producer.")
	}
	if err := producer.validator(ctx, producer.identity, expected.ProducerRevision); err != nil {
		return zero, 0, err
	}
	scope, chain, err := s.retainedDecisionScope(ctx, origin.target)
	if err != nil {
		return zero, 0, err
	}
	if !scope[occurrence.ConversationID] || expected.Target.ConversationID != occurrence.ConversationID || expected.Target.StandingAgentID != origin.target.StandingAgentID {
		return zero, 0, fmt.Errorf("work result: original admission is outside the committed child lineage")
	}
	files, err := s.archiveFiles()
	if err != nil {
		return zero, 0, err
	}
	file, path, id, info, epoch, err := openWorkReplaySnapshot(ctx, files, string(occurrence.ConversationID))
	if err != nil {
		return zero, 0, err
	}
	defer file.Close()
	var result seam.Result
	seen := false
	err = scanReplayLines(ctx, file, info.Size(), func(fields map[string]replayJSONSpan) error {
		line, err := replayLine(ctx, file, fields, string(occurrence.ConversationID), id, expected.WorkOriginID, expected.CommandID, operation)
		if err != nil {
			return err
		}
		if line.Kind != "result" || line.OperationID != string(operation) {
			return nil
		}
		if seen {
			return fmt.Errorf("work result: duplicate terminal result")
		}
		seen = true
		// Existing journal consumers cannot safely materialize a larger result.
		// Refuse rather than truncating a retained provider or host field.
		if err = replayField(file, fields["result"], &result, seam.MaxJournalPayload); err != nil {
			return fmt.Errorf("work result: full result is unavailable: %w", err)
		}
		if err = replayField(file, fields["sent_keyframe"], &result.SentKeyframe, seam.MaxJournalPayload); err != nil {
			return fmt.Errorf("work result: sent keyframe is unavailable: %w", err)
		}
		if err = replayField(file, fields["host_prompt_appends"], &result.HostPromptAppends, seam.MaxJournalPayload); err != nil {
			return fmt.Errorf("work result: host prompt appends are unavailable: %w", err)
		}
		return nil
	})
	if err == nil && !seen {
		err = errors.New("work result: retained terminal result disappeared")
	}
	if err == nil && (result.SchemaVersion != seam.SchemaResult || result.OperationID != operation || result.Causal.CommandID != expected.CommandID || result.ConversationID != occurrence.ConversationID || result.StandingAgentID != entry.Accepted.StandingAgentID || result.MessageID != entry.Accepted.MessageID || result.MessageGeneration != entry.Accepted.MessageGeneration || result.ReceiptID != receipt || result.Outcome != entry.Result.Outcome) {
		err = errors.New("work result: full terminal identity differs from retained admission")
	}
	if err == nil {
		err = verifyWorkReplaySnapshot(ctx, files, string(occurrence.ConversationID), path, file, info, epoch)
	}
	if err != nil {
		return zero, 0, err
	}
	if err = producer.validator(ctx, producer.identity, expected.ProducerRevision); err != nil {
		return zero, 0, err
	}
	if err = producer.validFor(s); err != nil {
		return zero, 0, err
	}
	work.mu.Lock()
	current, exists := work.origins[expected.WorkOriginID]
	if !exists || current.producer != producer.identity || current.origin.operationID != origin.operationID || current.origin.target != origin.target {
		work.mu.Unlock()
		return zero, 0, fmt.Errorf("work result: original child owner changed during inspection")
	}
	unlock, stable := lockReplayEpoch(ctx, files, version)
	if !stable {
		work.mu.Unlock()
		return zero, 0, fmt.Errorf("work result: retained history changed during inspection")
	}
	if !hub.mu.TryLock() {
		unlock()
		work.mu.Unlock()
		return zero, 0, fmt.Errorf("work result: child lineage is busy")
	}
	err = verifyRetainedDecisionScopeLocked(scope, chain)
	hub.mu.Unlock()
	unlock()
	work.mu.Unlock()
	if err != nil {
		return zero, 0, err
	}
	return result, version, nil
}
