package main

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func reopen(ctx context.Context, root string, r receipt) (receipt, error) {
	state, err := readState(root)
	if err != nil {
		return r, err
	}
	if err := restoreOriginalAttachments(&state); err != nil {
		return r, err
	}
	p, err := openProfile(ctx, root, false)
	if err != nil {
		return r, err
	}
	defer func() {
		if p != nil {
			_ = p.close()
		}
	}()
	r.LedgerIdentity = p.ledger.Identity()
	if r.LedgerIdentity != state.LedgerIdentity {
		return r, fmt.Errorf("reopen ledger identity changed: got %s want %s", r.LedgerIdentity, state.LedgerIdentity)
	}
	p.store.SetWorkBindingValidator(p.authority.ValidateWorkBinding)
	lifetime, cancel := context.WithCancel(ctx)
	defer cancel()
	producer, err := producerFor(p, lifetime, state.Producer, state.ProducerRev)
	if err != nil {
		return r, err
	}
	for i, expected := range state.Admissions {
		got, err := p.store.ReadChildAdmission(ctx, producer, expected.WorkOriginID)
		if err != nil {
			return r, fmt.Errorf("read admission %d: %w", i, err)
		}
		if !reflect.DeepEqual(got, expected) {
			return r, fmt.Errorf("admission %d changed during reopen", i)
		}
		replay, replayErr := p.store.AdmitChild(ctx, producer, state.Commands[i])
		if replayErr != nil || !reflect.DeepEqual(replay, expected) {
			return r, fmt.Errorf("closed-host replay %d changed or refused: %v", i, replayErr)
		}

		r.Admissions = append(r.Admissions, string(got.ReceiptID))
	}
	catalog, err := p.store.QueryConversations(ctx, seam.ConversationCatalogQuery{Limit: 100})
	if err != nil {
		return r, err
	}
	parentFound, children := false, 0
	byChild := make(map[seam.OpaqueID]seam.ChildAdmission, len(state.Admissions))
	for _, admission := range state.Admissions {
		byChild[admission.Child.ConversationID] = admission
	}
	for _, row := range catalog.Conversations {
		if row.ConversationID == state.Parent.Conversation.ConversationID {
			parentFound = true
			if row.HeadID != state.Parent.Conversation.HeadID || row.Generation != state.Parent.Conversation.Generation || row.RootConversationID != state.Parent.Conversation.ConversationID {
				return r, errors.New("parent head or ancestry changed during reopen")
			}
			if !row.IsCurrentMain {
				return r, errors.New("promoted parent is not current Main after reopen")
			}
		}
		if row.ParentConversationID != nil && *row.ParentConversationID == state.Parent.Conversation.ConversationID {
			children++
			admission, ok := byChild[row.ConversationID]
			if !ok || row.HeadID != admission.Child.HeadID || row.Generation != admission.Child.Generation || row.RootConversationID != admission.RootConversationID || row.BranchHeadID == nil || *row.BranchHeadID != admission.Source.HeadID || row.StandingAgentID != admission.Child.StandingAgentID {
				return r, fmt.Errorf("child %s ancestry or head changed during reopen", row.ConversationID)
			}
		}
	}
	if !parentFound || children != len(state.Admissions) {
		return r, fmt.Errorf("reopen ancestry count mismatch: parent=%t children=%d want=%d", parentFound, children, len(state.Admissions))
	}
	if err := expectRefusalCode(func() error {
		_, err := p.store.ValidateAttachment(ctx, *state.Commands[0].OriginalAttachment)
		return err
	}, "old host attachment after reopen", seam.CodeAttachmentStale); err != nil {
		return r, err
	}
	if err := observeStoredAdmissions(ctx, p, state.Admissions, state.Commands); err != nil {
		return r, err
	}
	r.Outcomes["provider-effect"] = "zero-dispatch-operations-and-messages"
	r.Outcomes["replay"] = "both-original-receipts-after-host-restart"
	endpoint, err := p.store.OpenEndpoint(ctx, seam.NewOpaqueID())
	if err != nil {
		return r, err
	}
	resumed, err := p.store.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: endpoint}, ConversationID: state.Parent.Conversation.ConversationID})
	if err != nil {
		return r, err
	}
	if resumed.Attachment == nil || resumed.Attachment.AttachmentID == state.Parent.Attachment.AttachmentID || resumed.Conversation != state.Parent.Conversation {
		return r, errors.New("fresh parent attachment did not preserve the original parent")
	}
	r.Outcomes["attachment"] = "old-host-closed-new-parent-view-opened"
	if err := p.store.CloseEndpoint(ctx, endpoint); err != nil {
		return r, err
	}
	if err := p.close(); err != nil {
		return r, fmt.Errorf("close profile: %w", err)
	}
	p = nil
	r.Parent = string(state.Parent.Conversation.ConversationID)
	r.Outcomes["readback"] = "typed-admissions-ancestry-heads-main-preserved"
	r.Outcomes["close"] = "fresh-endpoint-and-profile-closed"
	return r, nil
}
