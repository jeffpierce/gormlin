package conversation

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	defaultPendingWakeLimit = 25
	maxPendingWakeLimit     = 100
	maxPendingWakeBytes     = 16 << 20
)

// ReadWakeAdmission reads a wake admission through the producer scope.
// Current target, config, attachment and pending state are irrelevant to this
// read.
func (s *Store) ReadWakeAdmission(ctx context.Context, producer *WorkProducer, originID seam.OpaqueID) (out seam.WakeAdmission, err error) {
	defer func() {
		if err != nil && s != nil && s.log != nil {
			refusalLog(s.log, err, "conversation: wake admission read refused", "module", "conversation", "work_origin_id", safeLogID(originID),
				"code", admissionErrorCode(err), "cause_type", admissionErrorCause(err), "outcome", "refused")
		}
	}()
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	if originID == "" || len(originID) > 512 {
		return out, admissionProtocol("origin_id_shape", "The work origin identity is invalid.")
	}
	f := s.flight()
	f.mu.Lock()
	w := f.wakes[originID]
	f.mu.Unlock()
	if w == nil {
		return out, conversationMissing("work_origin_missing")
	}
	out = w.admission
	s.log.Info("conversation: wake admission read", "module", "conversation", "receipt", true,
		"work_origin_id", out.WorkOriginID, "command_id", out.CommandID, "wake_sequence", out.WakeSequence)
	return out, nil
}

// ReadPendingWakes returns one ordered snapshot for the exact standing-agent
// and conversation pair. It is a trusted host read and intentionally spans
// all producer identities that target the pair. Pass the returned CursorVersion
// with a positive ThroughSequence. Unversioned old cursors cannot be safely
// interpreted after restart; start again at zero to obtain a versioned cursor.
func (s *Store) ReadPendingWakes(ctx context.Context, standingAgentID, conversationID seam.OpaqueID, afterSequence int64, limit int, cursorVersion ...string) (out seam.PendingWakePage, err error) {
	if !boundedIdentity(string(standingAgentID), 512) || !boundedIdentity(string(conversationID), 512) || afterSequence < 0 {
		return out, admissionProtocol("pending_wake_bounds", "The pending wake target or sequence is invalid.")
	}
	if len(cursorVersion) > 1 || (len(cursorVersion) == 1 && cursorVersion[0] != seam.WakeVisibilityCursorVersion) || (afterSequence > 0 && len(cursorVersion) == 0) {
		return out, admissionProtocol("wake_cursor_refresh_required", "This wake cursor has no supported visibility version. Refresh from the first page.")
	}
	out.CursorVersion = seam.WakeVisibilityCursorVersion
	if limit == 0 {
		limit = defaultPendingWakeLimit
	}
	if limit < 1 || limit > maxPendingWakeLimit {
		return out, admissionProtocol("pending_wake_limit", "Pending wake page size must be between 1 and 100.")
	}
	target, err := readCoordinate(ctx, conversationID)
	if err != nil {
		return out, err
	}
	if target.StandingAgentID != standingAgentID {
		return out, generationStale("pending_wake_target_stale")
	}
	out.Target = target
	out.ThroughSequence = afterSequence
	f := s.flight()
	f.mu.Lock()
	if f.wakeVisibilityPending[conversationID] != 0 {
		f.mu.Unlock()
		return out, admissionConflict("wake_visibility_pending", "Pending wake publication is in progress. Retry the wake page.")
	}
	if err := f.checkInboxRehome(conversationID); err != nil {
		f.mu.Unlock()
		return out, err
	}
	if err := f.checkInboxClaimRecovery(conversationID); err != nil {
		f.mu.Unlock()
		return out, err
	}
	var candidates []seam.PendingWake
	for id, w := range f.wakes {
		r := f.inbox[id]
		a := w.admission
		if r == nil || r.item.State != "pending" || r.item.ConversationID != conversationID || a.Destination.StandingAgentID != standingAgentID || w.queueSequence <= afterSequence {
			continue
		}
		candidates = append(candidates, seam.PendingWake{Admission: a, QueueSequence: w.queueSequence, State: r.item.State, Input: w.command.Input})
	}
	f.mu.Unlock()
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].QueueSequence < candidates[j].QueueSequence
	})
	out.Wakes = make([]seam.PendingWake, 0, limit)
	for _, candidate := range candidates {
		if len(out.Wakes) == limit {
			out.HasMore = true
			break
		}
		out.Wakes = append(out.Wakes, candidate)
		out.ThroughSequence = candidate.QueueSequence
		encoded, marshalErr := json.Marshal(out)
		if marshalErr != nil {
			return out, marshalErr
		}
		if len(encoded) > maxPendingWakeBytes {
			out.Wakes = out.Wakes[:len(out.Wakes)-1]
			if len(out.Wakes) == 0 {
				return out, admissionProtocol("pending_wake_bytes", "A pending wake is too large for the bounded read page.")
			}
			out.ThroughSequence = out.Wakes[len(out.Wakes)-1].QueueSequence
			out.HasMore = true
			break
		}
	}
	s.log.Info("conversation: pending wakes read", "module", "conversation", "receipt", true,
		"standing_agent_id", standingAgentID, "conversation_id", conversationID, "after_sequence", afterSequence,
		"through_sequence", out.ThroughSequence, "count", len(out.Wakes), "has_more", out.HasMore)
	return out, nil
}
