package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	defaultPendingWakeLimit = 25
	maxPendingWakeLimit     = 100
	maxPendingWakeBytes     = 16 << 20
)

// ReadWakeAdmission reads an immutable wake receipt through the producer
// scope. Current target, config, attachment and pending state are irrelevant
// to this historical read.
func (s *Store) ReadWakeAdmission(ctx context.Context, producer *WorkProducer, originID seam.OpaqueID) (out seam.WakeAdmission, err error) {
	defer func() {
		if err != nil && s != nil && s.log != nil {
			s.log.Warn("conversation: wake admission read refused", "module", "conversation", "work_origin_id", safeLogID(originID),
				"code", admissionErrorCode(err), "cause_type", admissionErrorCause(err), "outcome", "refused")
		}
	}()
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	if originID == "" || len(originID) > 512 {
		return out, admissionProtocol("origin_id_shape", "The work origin identity is invalid.")
	}
	key, err := producerKey(producer.identity)
	if err != nil {
		return out, admissionProtocol("identity_digest", "The producer identity could not be read.")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	var resultJSON, originKind string
	err = tx.QueryRow(ctx, `SELECT result_json,origin_kind FROM work_origins WHERE work_origin_id=? AND producer_key=?`, string(originID), key).Scan(&resultJSON, &originKind)
	if errors.Is(err, sql.ErrNoRows) {
		return out, conversationMissing("work_origin_missing")
	}
	if err != nil {
		return out, err
	}
	if originKind != "wake" {
		return out, conversationMissing("wake_work_origin_kind_mismatch")
	}
	if err = json.Unmarshal([]byte(resultJSON), &out); err != nil {
		return out, admissionProtocol("receipt_corrupt", "The saved wake admission receipt is invalid.")
	}
	if out.SchemaVersion != seam.WakeAdmissionSchema || out.Producer != producer.identity || out.WorkOriginID != originID {
		return out, producerUnavailable("producer_scope_mismatch")
	}
	s.log.Info("conversation: wake admission read", "module", "conversation", "receipt", true,
		"work_origin_id", out.WorkOriginID, "command_id", out.CommandID, "wake_sequence", out.WakeSequence)
	return out, nil
}

// ReadPendingWakes returns one ordered snapshot for the exact standing-agent
// and conversation pair. It is a trusted host read and intentionally spans
// all producer identities that target the pair.
func (s *Store) ReadPendingWakes(ctx context.Context, standingAgentID, conversationID seam.OpaqueID, afterSequence int64, limit int) (out seam.PendingWakePage, err error) {
	if !boundedIdentity(string(standingAgentID), 512) || !boundedIdentity(string(conversationID), 512) || afterSequence < 0 {
		return out, admissionProtocol("pending_wake_bounds", "The pending wake target or sequence is invalid.")
	}
	if limit == 0 {
		limit = defaultPendingWakeLimit
	}
	if limit < 1 || limit > maxPendingWakeLimit {
		return out, admissionProtocol("pending_wake_limit", "Pending wake page size must be between 1 and 100.")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	target, err := coordinateTx(ctx, tx, conversationID)
	if err != nil {
		return out, err
	}
	if target.StandingAgentID != standingAgentID {
		return out, generationStale("pending_wake_target_stale")
	}
	out.Target = target
	out.ThroughSequence = afterSequence
	rows, err := tx.Query(ctx, `SELECT json_extract(w.result_json,'$.wake_sequence'),i.state,w.result_json,w.accepted_command_json
 FROM conversation_inbox i JOIN work_origins w ON w.work_origin_id=i.item_id
 WHERE w.destination_standing_agent_id=? AND i.conversation_id=? AND json_extract(w.result_json,'$.wake_sequence')>? AND i.state='pending' AND w.origin_kind='wake'
 ORDER BY json_extract(w.result_json,'$.wake_sequence') ASC LIMIT ?`, string(standingAgentID), string(conversationID), afterSequence, limit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	out.Wakes = make([]seam.PendingWake, 0, limit)
	for rows.Next() {
		var sequence int64
		var state, resultJSON, acceptedJSON string
		if err = rows.Scan(&sequence, &state, &resultJSON, &acceptedJSON); err != nil {
			return out, err
		}
		var admission seam.WakeAdmission
		if err = json.Unmarshal([]byte(resultJSON), &admission); err != nil || admission.SchemaVersion != seam.WakeAdmissionSchema || admission.WakeSequence != sequence ||
			admission.Destination.ConversationID != target.ConversationID ||
			admission.Destination.StandingAgentID != target.StandingAgentID || admission.WorkOriginID == "" {
			return out, admissionProtocol("receipt_corrupt", "A saved pending wake receipt is invalid.")
		}
		var canonical canonicalWakeCommand
		if err = json.Unmarshal([]byte(acceptedJSON), &canonical); err != nil || canonical.Action != wakeActionDiscriminator {
			return out, admissionProtocol("command_corrupt", "A saved pending wake command is invalid.")
		}
		command := canonical.WakeCreateCommand
		if canonical.OriginalAttachment != nil {
			a := canonical.OriginalAttachment
			command.OriginalAttachment = &seam.AttachmentCoordinate{Endpoint: a.Endpoint, AttachmentID: a.AttachmentID,
				AttachmentRevision: a.AttachmentRevision, ConversationID: a.ConversationID}
		}
		_, _, digest, canonicalErr := canonicalizeWakeCommand(command)
		if canonicalErr != nil || digest != admission.RequestDigest || command.CommandID != admission.CommandID {
			return out, admissionProtocol("command_corrupt", "A saved pending wake command is invalid.")
		}
		candidate := seam.PendingWake{Admission: admission, State: state, Input: command.Input}
		if len(out.Wakes) == limit {
			out.HasMore = true
			break
		}
		out.Wakes = append(out.Wakes, candidate)
		out.ThroughSequence = sequence
		encoded, marshalErr := json.Marshal(out)
		if marshalErr != nil {
			return out, marshalErr
		}
		if len(encoded) > maxPendingWakeBytes {
			out.Wakes = out.Wakes[:len(out.Wakes)-1]
			if len(out.Wakes) == 0 {
				return out, admissionProtocol("pending_wake_bytes", "A pending wake is too large for the bounded read page.")
			}
			out.ThroughSequence = out.Wakes[len(out.Wakes)-1].Admission.WakeSequence
			out.HasMore = true
			break
		}
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	s.log.Info("conversation: pending wakes read", "module", "conversation", "receipt", true,
		"standing_agent_id", standingAgentID, "conversation_id", conversationID, "after_sequence", afterSequence,
		"through_sequence", out.ThroughSequence, "count", len(out.Wakes), "has_more", out.HasMore)
	return out, nil
}
