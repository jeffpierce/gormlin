package conversation

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// AdmitInboxWake joins immutable source provenance and common inbox admission.
// It performs no provider work. A schedule's run is tried again when an
// admission failed, so its repeat returns the wake already queued for it.
func (s *Store) AdmitInboxWake(ctx context.Context, producer *WorkProducer, input seam.WakeCreateCommand) (seam.WakeAdmission, error) {
	var wake seam.WakeAdmission
	if s == nil {
		return wake, admissionProtocol("store_unavailable", "The wake admission store is unavailable.")
	}
	if err := producer.validFor(s); err != nil {
		return wake, err
	}
	if input.InboxOrigin == "goal" {
		return wake, admissionProtocol("goal_inbox_binding", "Goal continuation requires its goal binding.")
	}
	cmd, err := canonicalizeWakeCommand(input)
	if err != nil {
		return wake, err
	}
	if producer.identity.Kind == heartbeatOccurrenceProducer {
		if queued, found, err := s.queuedHeartbeatWake(ctx, producer, cmd); found || err != nil {
			return queued, err
		}
	}
	return s.admitWake(ctx, producer, cmd)
}

// heartbeatOccurrenceProducer is the producer kind of one run of a schedule.
const heartbeatOccurrenceProducer = "heartbeat.occurrence"

// queuedHeartbeatWake finds the wake an earlier admission of the same run
// queued, although its caller saw that admission fail or its process ended
// before it recorded the queueing. What the inbox queue log holds is put back
// first; while it cannot be read, whether the run is in it is unknown, so
// nothing is queued and the caller tries again.
func (s *Store) queuedHeartbeatWake(ctx context.Context, producer *WorkProducer, cmd seam.WakeCreateCommand) (seam.WakeAdmission, bool, error) {
	if err := s.restoreInboxWakes(ctx, cmd.CommandID); err != nil {
		return seam.WakeAdmission{}, false, err
	}
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, old := range f.wakes {
		if old.admission.Producer == producer.identity && old.command.CommandID == cmd.CommandID {
			s.log.Info("conversation.wake.repeat_returned", "module", "conversation", "receipt", true, "command_id", cmd.CommandID,
				"work_origin_id", old.admission.WorkOriginID, "conversation_id", cmd.Destination.ConversationID,
				"effect", "this run is already in the inbox; it was not queued again")
			return old.admission, true, nil
		}
	}
	return seam.WakeAdmission{}, false, nil
}

// FindHeartbeatWake checks an uncertain admission without creating work. Once
// a turn takes an item the queue log can be empty; its durable admission still
// names the exact occurrence, even when the turn never wrote a result.
func (s *Store) FindHeartbeatWake(ctx context.Context, p *WorkProducer, source string) (seam.OpaqueID, *seam.InboxDelivery, error) {
	if err := p.validFor(s); err != nil {
		return "", nil, err
	}
	if p.identity.Kind != heartbeatOccurrenceProducer || source == "" {
		return "", nil, producerUnavailable("heartbeat_producer_required")
	}
	cmd := seam.WakeCreateCommand{CommandID: p.identity.ResourceID, Destination: seam.ConversationCoordinate{ConversationID: p.identity.ConversationID}}
	if wake, found, err := s.queuedHeartbeatWake(ctx, p, cmd); found || err != nil {
		return wake.WorkOriginID, nil, err
	}
	if s.transcriptFiles == nil {
		return "", nil, nil
	}
	for _, id := range s.rolloverChain(ctx, p.identity.ConversationID) {
		results, _, admissions, err := s.transcriptFiles.TerminalResults(ctx, string(id))
		if err != nil {
			return "", nil, err
		}
		for op, line := range admissions {
			// Occurrence IDs are opaque hex; skip unrelated turns without
			// decoding their input and attachments.
			if !bytes.Contains(line.Accepted, []byte(cmd.CommandID)) {
				continue
			}
			var accepted seam.Accepted
			if err := json.Unmarshal(line.Accepted, &accepted); err != nil {
				return "", nil, err
			}
			for _, item := range accepted.InboxItems {
				if item.Origin != "wake" || item.SourceRef != source || item.ItemID == "" {
					continue
				}
				view := &seam.InboxDelivery{Item: item, Accepted: &accepted}
				for _, result := range results {
					if result.OperationID != op {
						continue
					}
					if err := json.Unmarshal(result.Result, &view.Result); err != nil {
						return "", nil, err
					}
				}
				s.log.Info("conversation.wake.already_taken", "module", "conversation", "command_id", cmd.CommandID, "work_origin_id", item.ItemID, "conversation_id", id, "operation_id", op, "has_result", view.Result != nil)
				return item.ItemID, view, nil
			}
		}
	}
	return "", nil, ctx.Err()
}
