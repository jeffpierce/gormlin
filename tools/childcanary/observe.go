package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// This read inspects durable bytes independently of the immutable result API.
// It complements typed catalog/readback with saved input and zero-effect proof.
func observeStoredAdmissions(ctx context.Context, p *profile, admissions []seam.ChildAdmission, commands []seam.ChildCreateCommand) error {
	tx, err := p.ledger.BeginRead(ctx)
	if err != nil {
		return err
	}
	defer tx.Close()
	var origins, dispatches, operations, messages, openAttachments, triggers int
	err = tx.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM work_origins),
 (SELECT count(*) FROM dispatch_intents),
 (SELECT count(*) FROM operations),
 (SELECT count(*) FROM messages),
 (SELECT count(*) FROM conversation_attachments WHERE closed=0),
 (SELECT count(*) FROM sqlite_master WHERE type='trigger' AND name=?)`, abortTrigger).
		Scan(&origins, &dispatches, &operations, &messages, &openAttachments, &triggers)
	if err != nil {
		return err
	}
	if origins != len(admissions) || dispatches != 0 || operations != 0 || messages != 0 || openAttachments != 0 || triggers != 0 {
		return fmt.Errorf("unexpected durable effects: origins=%d dispatch=%d operations=%d messages=%d open_attachments=%d triggers=%d", origins, dispatches, operations, messages, openAttachments, triggers)
	}
	for i, receipt := range admissions {
		var raw, digest string
		if err := tx.QueryRow(ctx, `SELECT accepted_command_json,request_digest FROM work_origins WHERE work_origin_id=?`, string(receipt.WorkOriginID)).Scan(&raw, &digest); err != nil {
			return err
		}
		sum := sha256.Sum256([]byte(raw))
		if hex.EncodeToString(sum[:]) != digest || digest != receipt.RequestDigest {
			return fmt.Errorf("stored command digest changed for origin %s", receipt.WorkOriginID)
		}
		var saved struct {
			seam.ChildCreateCommand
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
		if saved.Attachment == nil {
			return fmt.Errorf("stored original attachment missing for origin %s", receipt.WorkOriginID)
		}
		a := saved.Attachment
		saved.ChildCreateCommand.OriginalAttachment = &seam.AttachmentCoordinate{Endpoint: a.Endpoint, AttachmentID: a.AttachmentID, AttachmentRevision: a.AttachmentRevision, ConversationID: a.ConversationID}
		if !reflect.DeepEqual(saved.ChildCreateCommand, commands[i]) {
			return fmt.Errorf("stored accepted command differs for origin %s", receipt.WorkOriginID)
		}
	}
	return nil
}

func restoreOriginalAttachments(state *savedState) error {
	if state.Parent.Attachment == nil {
		return fmt.Errorf("saved parent attachment is missing")
	}
	for i := range state.Commands {
		a := state.Parent.Attachment
		state.Commands[i].OriginalAttachment = &seam.AttachmentCoordinate{Endpoint: state.ParentEndpoint, AttachmentID: a.AttachmentID, AttachmentRevision: a.Revision, ConversationID: state.Parent.Conversation.ConversationID}
	}
	return nil
}

func observeLiveChildren(ctx context.Context, p *profile, parent seam.ConversationCoordinate, admissions []seam.ChildAdmission) error {
	catalog, err := p.store.QueryConversations(ctx, seam.ConversationCatalogQuery{Limit: 100})
	if err != nil {
		return err
	}
	if catalog.StandingRoute.Target != parent || catalog.Revision != admissions[len(admissions)-1].CatalogRevision {
		return fmt.Errorf("admission, replay or refusal changed Main/head/catalog unexpectedly")
	}
	for _, expected := range admissions {
		found := false
		for _, row := range catalog.Conversations {
			if row.ConversationID != expected.Child.ConversationID {
				continue
			}
			found = true
			if row.HeadID != expected.Child.HeadID || row.Generation != 0 || row.ParentConversationID == nil || *row.ParentConversationID != parent.ConversationID || row.RootConversationID != parent.ConversationID || row.BranchHeadID == nil || *row.BranchHeadID != parent.HeadID {
				return fmt.Errorf("new child catalog ancestry differs from its admission")
			}
		}
		if !found {
			return fmt.Errorf("admitted child is missing from the live catalog")
		}
	}
	return nil
}
