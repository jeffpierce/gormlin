package main

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func wakeReopen(ctx context.Context, root string, r receipt) (receipt, error) {
	state, err := readWakeState(root)
	if err != nil {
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
		return r, errors.New("wake reopen ledger identity changed")
	}
	p.store.SetWorkBindingValidator(p.authority.ValidateWorkBinding)
	lifetime, cancel := context.WithCancel(ctx)
	defer cancel()
	producers := make([]*conversation.WorkProducer, len(state.Producers))
	for i, saved := range state.Producers {
		producers[i], err = producerFor(p, lifetime, saved.Identity, saved.Revision)
		if err != nil {
			return r, err
		}
		attachment := saved.Attachment
		attachment.Endpoint = saved.Endpoint
		if saved.HasOriginalAttachment {
			state.Commands[i].OriginalAttachment = &attachment
		}
	}
	childState, err := readState(root)
	if err != nil {
		return r, err
	}
	for i, expected := range state.Admissions {
		got, err := p.store.ReadWakeAdmission(ctx, producers[i], expected.WorkOriginID)
		if err != nil {
			return r, fmt.Errorf("read wake admission %d: %w", i, err)
		}
		if !reflect.DeepEqual(got, expected) {
			return r, fmt.Errorf("wake admission %d changed during reopen", i)
		}
		replay, err := p.store.AdmitWake(ctx, producers[i], state.Commands[i])
		if err != nil || !reflect.DeepEqual(replay, expected) {
			return r, fmt.Errorf("wake replay %d changed or refused: %v", i, err)
		}
		if err := expectRefusalCode(func() error {
			_, err := p.store.ReadChildAdmission(ctx, producers[i], expected.WorkOriginID)
			return err
		}, "child read of wake", seam.CodeConversationMissing); err != nil {
			return r, err
		}
		r.Admissions = append(r.Admissions, string(got.ReceiptID))
	}
	if err := expectRefusalCode(func() error {
		_, err := p.store.ReadWakeAdmission(ctx, producers[0], childState.Admissions[0].WorkOriginID)
		return err
	}, "wake read of child", seam.CodeConversationMissing); err != nil {
		return r, err
	}
	if err := observePendingWakes(ctx, p, state.Parent.Conversation, state.Admissions, state.Commands); err != nil {
		return r, err
	}
	endpoint, err := p.store.OpenEndpoint(ctx, seam.NewOpaqueID())
	if err != nil {
		return r, err
	}
	resumed, err := p.store.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: endpoint}, ConversationID: state.Parent.Conversation.ConversationID})
	if err != nil || resumed.Attachment == nil {
		return r, fmt.Errorf("open fresh wake replay attachment: %w", err)
	}
	fresh := attachmentCoordinate(endpoint, *resumed.Attachment)
	page, err := p.store.ReadFrames(ctx, fresh, 0, 1)
	if err != nil {
		return r, fmt.Errorf("read fresh wake frames: %w", err)
	}
	if !page.HasMore || len(page.Frames) != 1 {
		return r, errors.New("fresh wake frame page did not expose bounded HasMore")
	}
	if page.Frames[0].FrameID != state.Admissions[0].Frame.FrameID {
		return r, errors.New("fresh attachment changed first wake frame id")
	}
	secondPage, err := p.store.ReadFrames(ctx, fresh, page.ThroughSequence, 10)
	if err != nil || len(secondPage.Frames) < 1 {
		return r, fmt.Errorf("read continuation wake frames: %v", err)
	}
	if secondPage.Frames[0].FrameID != state.Admissions[1].Frame.FrameID {
		return r, errors.New("fresh attachment changed second wake frame id")
	}
	before, err := p.store.ReadPendingWakes(ctx, state.Parent.Conversation.StandingAgentID, state.Parent.Conversation.ConversationID, 0, 25)
	if err != nil {
		return r, err
	}
	if len(before.Wakes) != 2 || before.Wakes[0].State != "pending" || before.Wakes[1].State != "pending" {
		return r, errors.New("wake acknowledgement precondition is not two pending wakes")
	}
	if err := p.store.AcknowledgeFrames(ctx, fresh, secondPage.ThroughSequence); err != nil {
		return r, fmt.Errorf("acknowledge fresh wake frames: %w", err)
	}
	after, err := p.store.ReadPendingWakes(ctx, state.Parent.Conversation.StandingAgentID, state.Parent.Conversation.ConversationID, 0, 25)
	if err != nil {
		return r, err
	}
	if !reflect.DeepEqual(after, before) {
		return r, errors.New("frame acknowledgement changed or consumed pending wakes")
	}
	ackPage, err := p.store.ReadFrames(ctx, fresh, 0, 10)
	if err != nil || ackPage.Attachment.AcknowledgedSequence < secondPage.ThroughSequence {
		return r, errors.New("frame acknowledgement watermark was not durable")
	}
	catalog, err := p.store.QueryConversations(ctx, seam.ConversationCatalogQuery{Limit: 100})
	if err != nil {
		return r, err
	}
	if catalog.StandingRoute.Target != state.Parent.Conversation || !catalogHasMain(catalog, state.Parent.Conversation.ConversationID) {
		return r, errors.New("wake reopen changed parent Main/head")
	}
	if err := observeStoredWakes(ctx, p, state, true); err != nil {
		return r, err
	}
	if err := p.store.CloseEndpoint(ctx, endpoint); err != nil {
		return r, err
	}
	if err := p.close(); err != nil {
		return r, err
	}
	p = nil
	r.Parent = string(state.Parent.Conversation.ConversationID)
	r.Outcomes["wake-reopen"] = "fresh-producer-readback-and-exact-replay"
	r.Outcomes["cross-kind-read"] = "child-read-rejects-wake-and-wake-read-rejects-child"
	r.Outcomes["wake-frame-redrive"] = "same-frame-ids-on-fresh-attachment-pagination-and-ack"
	r.Outcomes["pending-preserved"] = "frame-ack-independent-of-pending-count"
	r.Outcomes["provider-effect"] = "zero-dispatch-operations-and-messages"
	return r, nil
}

func catalogHasMain(catalog seam.ConversationCatalog, id seam.OpaqueID) bool {
	return catalog.StandingRoute.Target.ConversationID == id
}
