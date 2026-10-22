package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func observePendingWakes(ctx context.Context, p *profile, target seam.ConversationCoordinate, admissions []seam.WakeAdmission, commands []seam.WakeCreateCommand) error {
	first, err := p.store.ReadPendingWakes(ctx, target.StandingAgentID, target.ConversationID, 0, 1)
	if err != nil {
		return err
	}
	if len(first.Wakes) != 1 || !first.HasMore || first.ThroughSequence != admissions[0].WakeSequence {
		return errors.New("pending wake pagination did not expose ordered continuation")
	}
	second, err := p.store.ReadPendingWakes(ctx, target.StandingAgentID, target.ConversationID, first.ThroughSequence, 25)
	if err != nil {
		return err
	}
	if len(second.Wakes) != 1 || second.HasMore || second.Wakes[0].Admission.WorkOriginID != admissions[1].WorkOriginID {
		return errors.New("pending wake continuation lost the second source")
	}
	empty, err := p.store.ReadPendingWakes(ctx, target.StandingAgentID, target.ConversationID, second.ThroughSequence, 25)
	if err != nil {
		return err
	}
	if len(empty.Wakes) != 0 || empty.HasMore || empty.ThroughSequence != second.ThroughSequence {
		return errors.New("empty pending wake continuation did not preserve its through sequence")
	}
	for i, page := range []seam.PendingWake{first.Wakes[0], second.Wakes[0]} {
		if page.State != "pending" || !reflect.DeepEqual(page.Admission, admissions[i]) || !reflect.DeepEqual(page.Input, commands[i].Input) {
			return fmt.Errorf("pending wake %d readback changed", i)
		}
	}
	return nil
}

func observeWakeFrames(ctx context.Context, p *profile, attachment seam.AttachmentCoordinate, admissions []seam.WakeAdmission) error {
	page, err := p.store.ReadFrames(ctx, attachment, 0, 1)
	if err != nil {
		return err
	}
	if len(page.Frames) != 1 || !page.HasMore || page.Frames[0].FrameID != admissions[0].Frame.FrameID {
		return errors.New("wake frame pagination or first id mismatch")
	}
	next, err := p.store.ReadFrames(ctx, attachment, page.ThroughSequence, 10)
	if err != nil {
		return err
	}
	if len(next.Frames) != 1 || next.HasMore || next.Frames[0].FrameID != admissions[1].Frame.FrameID {
		return errors.New("wake frame continuation or second id mismatch")
	}
	return nil
}

func observeStoredWakes(ctx context.Context, p *profile, state savedWakeState, requireAcknowledged bool) error {
	tx, err := p.ledger.BeginRead(ctx)
	if err != nil {
		return err
	}
	defer tx.Close()
	var origins, pending, owners, deliveries, acknowledged, dispatches, operations, messages int
	if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM work_origins WHERE origin_kind='wake'), (SELECT count(*) FROM pending_wakes), (SELECT count(*) FROM conversation_frame_operations o JOIN work_origins w ON w.operation_id=o.operation_id WHERE w.origin_kind='wake'), (SELECT count(*) FROM frame_deliveries d JOIN conversation_frames f ON f.frame_id=d.frame_id AND f.event_key='work.queued'), (SELECT count(*) FROM frame_deliveries d JOIN conversation_frames f ON f.frame_id=d.frame_id AND f.event_key='work.queued' WHERE d.acknowledged=1), (SELECT count(*) FROM dispatch_intents), (SELECT count(*) FROM operations), (SELECT count(*) FROM messages)`).Scan(&origins, &pending, &owners, &deliveries, &acknowledged, &dispatches, &operations, &messages); err != nil {
		return err
	}
	if origins != len(state.Admissions) || pending != len(state.Admissions) || owners != len(state.Admissions) || deliveries < len(state.Admissions) || dispatches != 0 || operations != 0 || messages != 0 || (requireAcknowledged && acknowledged < len(state.Admissions)) {
		return fmt.Errorf("unexpected wake durable effects: origins=%d pending=%d owners=%d deliveries=%d acknowledged=%d dispatch=%d operations=%d messages=%d", origins, pending, owners, deliveries, acknowledged, dispatches, operations, messages)
	}
	for i, admission := range state.Admissions {
		var raw, digest string
		if err := tx.QueryRow(ctx, `SELECT accepted_command_json,request_digest FROM work_origins WHERE work_origin_id=? AND origin_kind='wake'`, string(admission.WorkOriginID)).Scan(&raw, &digest); err != nil {
			return err
		}
		sum := sha256.Sum256([]byte(raw))
		if hex.EncodeToString(sum[:]) != digest || digest != admission.RequestDigest {
			return fmt.Errorf("stored wake digest changed for origin %s", admission.WorkOriginID)
		}
		var saved struct {
			seam.WakeCreateCommand
			Attachment *struct {
				Endpoint           seam.SurfaceEndpoint `json:"endpoint"`
				AttachmentID       seam.OpaqueID        `json:"attachment_id"`
				AttachmentRevision int64                `json:"attachment_revision"`
				ConversationID     seam.OpaqueID        `json:"conversation_id"`
			} `json:"original_attachment"`
		}
		if err := json.Unmarshal([]byte(raw), &saved); err != nil {
			return err
		}
		if (saved.Attachment != nil) != state.Producers[i].HasOriginalAttachment {
			return fmt.Errorf("stored wake attachment presence changed for origin %s", admission.WorkOriginID)
		}
		if a := saved.Attachment; a != nil {
			saved.WakeCreateCommand.OriginalAttachment = &seam.AttachmentCoordinate{Endpoint: a.Endpoint, AttachmentID: a.AttachmentID, AttachmentRevision: a.AttachmentRevision, ConversationID: a.ConversationID}
		}
		if !reflect.DeepEqual(saved.WakeCreateCommand, state.Commands[i]) {
			return fmt.Errorf("stored wake command differs for origin %s", admission.WorkOriginID)
		}
	}
	return nil
}
