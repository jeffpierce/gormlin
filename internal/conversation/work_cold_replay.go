package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (w *WorkDispatch) prepareRetainedWork(ctx context.Context, origin dispatchOrigin) (*seam.Accepted, error) {
	claim, err := reserveOwnedCommand(commandOwnerDispatch, w.command.CommandID, workCommandReservationIdentity(w.command, w.producer.identity))
	if err != nil {
		return nil, err
	}
	defer claim.finish(true)
	ctx = withCommandClaim(ctx, claim)
	if prior, replayErr := w.replayDecision(ctx); replayErr != nil || prior != nil {
		return prior, replayErr
	}
	if prior, replayErr := w.replay(ctx); replayErr != nil || prior != nil {
		return prior, replayErr
	}
	if claim.existing {
		return nil, admissionConflict("work_command_owned", "This work command belongs to another retained action.")
	}
	return w.retainedWorkReplay(ctx, origin)
}

// retainedWorkReplay scans only while the exact command reservation is held.
// A clean absence is usable solely for an independently proven fresh host
// plan; it is not proof about a previously deleted transcript.
//
// The scan reads the retained history pinned at one instant. While the
// reservation is held no other owner in this process can write this command,
// so a line appended after that instant (another conversation streaming its
// reply) cannot change the answer and does not fail the read. A move,
// replacement, shortening or uncertain write of a pinned transcript still
// fails it, as does a change to the lineage checked below.
func (w *WorkDispatch) retainedWorkReplay(ctx context.Context, origin dispatchOrigin) (*seam.Accepted, error) {
	if _, err := requireWorkReplayClaim(ctx, w.command, w.producer.identity); err != nil {
		return nil, err
	}
	if files, filesErr := w.store.archiveFiles(); filesErr == nil {
		ctx, _ = withWorkReplayPin(ctx, files)
	}
	occurrence, version, err := w.store.scanRetainedWorkCommand(ctx, w.command.CommandID)
	if err != nil {
		return nil, typedAdmissionError(err, seam.CodeRouteUnavailable, seam.PhaseRouting, "work_replay_unavailable", "Retained work history cannot be verified; retry after recovery.")
	}
	requested, err := json.Marshal(w.command)
	if err != nil {
		return nil, err
	}
	var accepted *seam.Accepted
	if occurrence.Found {
		if occurrence.Legacy {
			return nil, journalError(seam.CodeRouteUnavailable, "work_replay_legacy", "The original work command lacks replay evidence and needs reconciliation.")
		}
		switch {
		case occurrence.Admission != nil && occurrence.Decision == nil:
			entry := occurrence.Admission
			retained, marshalErr := json.Marshal(entry.Command)
			if marshalErr != nil || string(retained) != string(requested) {
				return nil, admissionConflict("work_replay_changed", "This work command has a different retained request.")
			}
			if entry.Legacy || entry.Origin.Work == nil || entry.Origin.Work.Producer != w.producer.identity || entry.Origin.Work.WorkOriginID != w.command.WorkOriginID || entry.Origin.Work.OriginOperationID != origin.operationID || entry.Sequence != normalizedWorkSequence(w.command.Sequence) {
				return nil, journalError(seam.CodeRouteUnavailable, "work_replay_identity", "The original work admission identity cannot be verified.")
			}
			value := entry.Accepted
			accepted = &value
		case occurrence.Decision != nil && occurrence.Admission == nil:
			entry := occurrence.Decision
			retained, marshalErr := json.Marshal(entry.Decision.Command)
			if marshalErr != nil || string(retained) != string(requested) {
				return nil, admissionConflict("work_replay_changed", "This work command has a different retained request.")
			}
			if entry.Producer != w.producer.identity || entry.Decision.WorkOriginID != w.command.WorkOriginID {
				return nil, journalError(seam.CodeRouteUnavailable, "work_replay_identity", "The original work decision identity cannot be verified.")
			}
			value := entry.Decision.Observation
			accepted = &value
		default:
			return nil, journalError(seam.CodeRouteUnavailable, "work_replay_ambiguous", "The retained work outcome is ambiguous.")
		}
		if occurrence.ConversationID != w.command.Target.ConversationID {
			return nil, admissionConflict("work_replay_target", "This work command belongs to another retained conversation.")
		}
	}
	chain, ids, err := w.replayLineage(ctx, origin.target.ConversationID, w.command.Target.ConversationID, origin.target.StandingAgentID)
	if err != nil {
		return nil, typedAdmissionError(err, seam.CodeRouteUnavailable, seam.PhaseRouting, "work_replay_lineage", "The original work lineage cannot be verified.")
	}
	files, err := w.store.archiveFiles()
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	work.mu.Lock()
	defer work.mu.Unlock()
	current, exists := work.origins[w.command.WorkOriginID]
	if !exists || current.producer != w.producer.identity || current.origin.operationID != origin.operationID {
		return nil, journalError(seam.CodeRouteUnavailable, "work_replay_origin_changed", "The original work owner changed during verification.")
	}
	if !occurrence.Found && !w.isFreshHostPlanLocked(requested) {
		return nil, journalError(seam.CodeRouteUnavailable, "work_replay_absence_unknown", "The original work history is unavailable; a new operation cannot be inferred.")
	}
	unlock, stable := lockReplayEpoch(ctx, files, version)
	if !stable {
		return nil, journalError(seam.CodeRouteUnavailable, "work_replay_changed_during_read", "Work history changed during verification; retry.")
	}
	defer unlock()
	if !hub.mu.TryLock() {
		return nil, journalError(seam.CodeRouteUnavailable, "work_replay_hub_busy", "Work lineage is busy; retry verification.")
	}
	defer hub.mu.Unlock()
	for _, id := range ids {
		if err = rolloverReadIssueLocked(id); err != nil {
			return nil, err
		}
	}
	for _, retained := range chain {
		record := hub.rollovers[retained.CommandID]
		if record == nil || record.preparing || record.settling || !reflect.DeepEqual(record.view, retained) {
			return nil, journalError(seam.CodeRouteUnavailable, "work_replay_lineage_changed", "The retained work lineage changed; retry.")
		}
	}
	return accepted, nil
}

func (w *WorkDispatch) replayLineage(ctx context.Context, first, target, agent seam.OpaqueID) ([]seam.ContextRollover, []seam.OpaqueID, error) {
	if first == "" || target == "" || agent == "" || w.command.Target.StandingAgentID != agent {
		return nil, nil, errors.New("work lineage identity is incomplete")
	}
	seen := map[seam.OpaqueID]bool{}
	var chain []seam.ContextRollover
	var ids []seam.OpaqueID
	for current := first; ; {
		if seen[current] || len(ids) >= 64 {
			return nil, nil, errors.New("work lineage is cyclic or exceeds its bound")
		}
		seen[current] = true
		ids = append(ids, current)
		if current == target {
			return chain, ids, nil
		}
		record, err := w.store.ReadContextSuccessor(ctx, current)
		if err != nil {
			return nil, nil, err
		}
		if record.Predecessor.ConversationID != current || record.Successor == nil {
			return nil, nil, errors.New("committed work successor is unavailable")
		}
		if err = validateCommittedRollover(ctx, record, agent); err != nil {
			return nil, nil, err
		}
		chain = append(chain, record)
		current = record.Successor.ConversationID
	}
}
