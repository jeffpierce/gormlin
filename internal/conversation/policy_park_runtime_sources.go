package conversation

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// policyParkRuntimeSources reacquires the general settings the operation was
// accepted under (the configuration authority's current snapshot, which must
// still be that revision), the operation's working turns, and the next
// sequence of the held stream from the retained stream frames.
func (s *Store) policyParkRuntimeSources(ctx context.Context, operationID, streamID seam.OpaqueID, revision uint64, checkpoint seam.PolicyParkCheckpoint) (seam.PolicyParkRuntime, error) {
	var out seam.PolicyParkRuntime
	if s.standingAuthority == nil {
		s.log.Error("conversation.policy_park.runtime_settings_unavailable", "module", "conversation", "operation_id", operationID)
		return out, journalError(seam.CodePolicyUnavailable, "policy_park_settings_unavailable", "The configuration authority is not connected.")
	}
	snapshot := s.standingAuthority.Current()
	if snapshot.Revision != revision {
		s.log.Warn("conversation.policy_park.runtime_settings_moved", "module", "conversation", "operation_id", operationID,
			"accepted_revision", revision, "current_revision", snapshot.Revision)
		return out, policyParkMalformed("runtime_config_revision_moved", nil)
	}
	working, err := readWorkingTurnsTx(ctx, string(operationID))
	if err != nil {
		return out, err
	}
	if working != nil {
		out.WorkingRevision = working.Revision
	}
	next, err := policyParkStreamCursor(operationID, streamID)
	if err != nil {
		s.log.Warn("conversation.policy_park.runtime_stream_rejected", "module", "conversation", "operation_id", operationID,
			"stream_id", streamID, "cause", err.Error())
		return out, err
	}
	out.ConfigRevision, out.GeneralSettings, out.WorkingTurns = revision, config.GeneralSettingsForSnapshot(snapshot.Config), working
	out.StreamID, out.NextStreamSequence = streamID, next
	s.log.Debug("conversation.policy_park.runtime_sources", "module", "conversation", "operation_id", operationID, "stream_id", streamID,
		"config_revision", revision, "working_revision", out.WorkingRevision, "next_stream_sequence", next, "phase", checkpoint.Phase)
	return out, nil
}

// policyParkStreamCursor counts the held stream's contiguous events. A stream
// id used by another operation, or an operation already terminal, is refused.
func policyParkStreamCursor(operationID, streamID seam.OpaqueID) (int64, error) {
	intent, ok := dispatchIntentFor(string(operationID))
	if !ok {
		return 0, policyParkMalformed("runtime_dispatch_missing", nil)
	}
	var own []seam.StreamEvent
	var order []int64
	for _, frame := range journalFramesAfter(intent.ConversationID, 0) {
		if frame.OperationID == operationID && (frame.EventKey == "result" || frame.EventKey == "error") {
			return 0, policyParkMalformed("runtime_dispatch_already_terminal", nil)
		}
		if frame.SchemaVersion != seam.SchemaStreamEvent {
			continue
		}
		var event seam.StreamEvent
		if json.Unmarshal(frame.Payload, &event) != nil {
			return 0, policyParkMalformed("runtime_stream_event_invalid", nil)
		}
		if event.StreamID == streamID && frame.OperationID != operationID {
			return 0, policyParkMalformed("runtime_stream_cross_operation", nil)
		}
		if frame.OperationID == operationID {
			if event.StreamID != streamID || event.OperationID != operationID {
				return 0, policyParkMalformed("runtime_stream_identity_mismatch", nil)
			}
			own, order = append(own, event), append(order, frame.ConversationSequence)
		}
	}
	index := make([]int, len(own))
	for i := range index {
		index[i] = i
	}
	sort.Slice(index, func(a, b int) bool { return order[index[a]] < order[index[b]] })
	var next int64
	for _, i := range index {
		event := own[i]
		if event.Sequence != next || event.Terminal != event.EventType.Terminal() || (event.EventType.Terminal() && event.EventType != seam.StreamMessageCompleted) {
			return 0, policyParkMalformed("runtime_stream_sequence_invalid", nil)
		}
		next++
	}
	return next, nil
}
