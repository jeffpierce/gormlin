package teams

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// replaySend answers before reading routing or membership. admitLocked
// repeats the lookup at the append point to cover concurrent retries.
func (s *Store) replaySend(ctx context.Context, req MessageRequest) (SendReply, bool, error) {
	s.mu.Lock()
	if err := s.loadLocked(); err != nil {
		s.mu.Unlock()
		return SendReply{}, false, err
	}
	rec, err := s.findCommandLocked(req)
	var messageID string
	if rec != nil {
		messageID = rec.m.MessageID
	}
	s.mu.Unlock()
	if err != nil {
		if errors.Is(err, ErrCommandConflict) {
			s.log.Warn("teams.send_command_conflict", "command_id", req.CommandID, "channel", req.Channel, "cause", err.Error())
			return SendReply{}, false, preAdmission(err)
		}
		return SendReply{}, false, err
	}
	if messageID == "" {
		return SendReply{}, false, nil
	}
	message, deliveries, err := s.LoadByID(ctx, messageID)
	if err != nil {
		return SendReply{}, true, err
	}
	s.logCommandReplay(&message)
	return SendReply{SchemaVersion: SchemaVersion, Message: message, Deliveries: deliveries}, true, nil
}

func (s *Store) findCommandLocked(req MessageRequest) (*msgRec, error) {
	if err := s.uncertainCommands[req.CommandID]; err != nil {
		return nil, err
	}
	rec := s.commands[req.CommandID]
	if rec == nil {
		return nil, nil
	}
	owner := req.OwnerID
	if owner == "" {
		owner = req.SenderID
	}
	message := rec.m
	if message.OwnerID != owner || message.SenderID != req.SenderID || message.Channel != req.Channel ||
		message.TargetAgentID != req.TargetAgentID || message.ChannelID != req.ChannelID || message.Body != req.Body {
		return nil, ErrCommandConflict
	}
	if (rec.initialDeliveryCount != 0 && rec.routeSelection == nil && req.RouteModel != nil) ||
		(rec.routeSelection != nil && (req.RouteModel == nil || !seam.SameRouteModelSelection(*rec.routeSelection, *req.RouteModel))) {
		return nil, ErrCommandConflict
	}
	// Each initial row creates one delivery ID; a settlement only changes
	// a known delivery. Historical fan-out has no recorded expected count,
	// and cold recovery can settle even a delivery from a partial admission.
	expected := rec.initialDeliveryCount
	if expected == 0 && message.Channel == ChannelAgent && len(rec.ds) == 1 && rec.ds[0].TargetAgentID == message.TargetAgentID {
		expected = 1
	}
	if expected <= 0 || len(rec.ds) != expected {
		s.log.Warn("teams.send_replay_unproven", "command_id", req.CommandID, "message_id", message.MessageID,
			"channel", message.Channel, "channel_id", message.ChannelID, "deliveries", len(rec.ds), "expected_deliveries", expected,
			"cause", errAdmissionUnproven.Error())
		return nil, errAdmissionUnproven
	}
	return rec, nil
}

func retainedSelection(choice *seam.RouteModelIntent) *seam.RouteModelIntent {
	if choice == nil {
		return nil
	}
	return &seam.RouteModelIntent{
		AccountID: choice.AccountID, RouteInstanceID: choice.RouteInstanceID, RouteTypeID: choice.RouteTypeID,
		BillingLaneID: choice.BillingLaneID, VendorModelID: choice.VendorModelID, ExecutionMode: choice.ExecutionMode,
		ExplicitUnverified: choice.ExplicitUnverified, PoolID: choice.PoolID,
	}
}

func (s *Store) logCommandReplay(message *Message) {
	s.log.Info("teams.send_replayed", "command_id", message.CommandID, "message_id", message.MessageID,
		"channel", message.Channel, "channel_id", message.ChannelID, "effect", "existing message; no new wake")
}
