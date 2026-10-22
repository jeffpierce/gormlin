package main

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func create(ctx context.Context, root string, r receipt) (receipt, error) {
	p, err := openProfile(ctx, root, true)
	if err != nil {
		return r, err
	}
	defer func() {
		if p != nil {
			_ = p.close()
		}
	}()
	r.LedgerIdentity = p.ledger.Identity()
	r.Outcomes["profile"] = "opened-isolated"

	route, err := p.store.EnsureStandingRoute(ctx)
	if err != nil {
		return r, err
	}
	hostID := seam.NewOpaqueID()
	endpoint, err := p.store.OpenEndpoint(ctx, hostID)
	if err != nil {
		return r, err
	}
	parent, err := p.store.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: endpoint}, StandingRouteID: route.RouteID, ExpectedRouteRevision: route.Revision, Title: "Child canary parent"})
	if err != nil {
		return r, err
	}
	if parent.Attachment == nil {
		return r, errors.New("parent creation did not return an attachment")
	}
	snapshot := p.authority.Current()
	if snapshot.Config.Providers == nil {
		return r, errors.New("isolated configuration has no normalized provider state")
	}
	binding, configRevision, err := bindingIntent(*snapshot.Config.Providers)
	if err != nil {
		return r, err
	}
	identity := seam.WorkProducerIdentity{Kind: "conversation.new.receipt", ResourceID: parent.ReceiptID, PrincipalID: endpoint.PrincipalID, StandingAgentID: parent.Conversation.StandingAgentID, ConversationID: parent.Conversation.ConversationID}
	p.store.SetWorkBindingValidator(p.authority.ValidateWorkBinding)
	lifetime, cancel := context.WithCancel(ctx)
	defer cancel()
	producer, err := producerFor(p, lifetime, identity, parent.CatalogRevision)
	if err != nil {
		return r, err
	}
	commands, admissions, err := admitSiblings(ctx, p, producer, parent.Conversation, endpoint, *parent.Attachment, identity, parent.CatalogRevision, binding, configRevision)
	if err != nil {
		return r, err
	}
	r.Outcomes["admission"] = "two-siblings-accepted"
	r.Outcomes["atomic-rollback"] = "triggered-final-insert-rolled-back-without-rows"
	for _, a := range admissions {
		r.Admissions = append(r.Admissions, string(a.ReceiptID))
	}
	if err := exerciseRefusals(ctx, p, producer, parent.Conversation, identity, parent.CatalogRevision, binding, configRevision, commands, len(admissions)); err != nil {
		return r, err
	}
	if err := observeLiveChildren(ctx, p, parent.Conversation, admissions); err != nil {
		return r, err
	}
	r.Outcomes["parent-preservation"] = "main-and-parent-head-unchanged-by-admission"
	r.Outcomes["refusals"] = "changed-input-stale-coordinate-missing-actor-binding-config"
	if err := detachAndPromote(ctx, p, endpoint, route, parent); err != nil {
		return r, err
	}
	if replay, err := p.store.AdmitChild(ctx, producer, commands[0]); err != nil || !reflect.DeepEqual(replay, admissions[0]) {
		return r, fmt.Errorf("replay after detach changed or refused: %v", err)
	}
	stale := commands[0]
	stale.CommandID = seam.NewOpaqueID()
	stale.OriginalAttachment = &seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: parent.Attachment.AttachmentID, AttachmentRevision: parent.Attachment.Revision, ConversationID: parent.Conversation.ConversationID}
	if err := expectRefusalCode(func() error { _, err := p.store.AdmitChild(ctx, producer, stale); return err }, "detached original attachment", seam.CodeAttachmentStale); err != nil {
		return r, err
	}
	r.Outcomes["detach-promote-replay"] = "parent-detached-main-moved-parent-promoted-replay-stable"
	state := savedState{LedgerIdentity: p.ledger.Identity(), Producer: identity, ProducerRev: parent.CatalogRevision, Parent: parent, ParentEndpoint: endpoint, Binding: binding, ConfigRevision: configRevision, Commands: commands, Admissions: admissions}
	if err := writeState(root, state); err != nil {
		return r, err
	}
	if err := p.store.CloseEndpoint(ctx, endpoint); err != nil {
		return r, err
	}
	if err := observeStoredAdmissions(ctx, p, admissions, commands); err != nil {
		return r, err
	}
	r.Outcomes["durable-input"] = "saved-input-digest-and-host-attachment-match"
	r.Outcomes["provider-effect"] = "zero-dispatch-operations-and-messages"
	if err := p.close(); err != nil {
		return r, fmt.Errorf("close profile: %w", err)
	}
	p = nil
	r.Parent = string(parent.Conversation.ConversationID)
	r.Outcomes["close"] = "endpoint-and-profile-closed"
	return r, nil
}

func admitSiblings(ctx context.Context, p *profile, producer *conversation.WorkProducer, parent seam.ConversationCoordinate, endpoint seam.SurfaceEndpoint, parentAttachment seam.ConversationAttachment, identity seam.WorkProducerIdentity, producerRevision int64, binding seam.WorkBindingIntent, configRevision uint64) ([]seam.ChildCreateCommand, []seam.ChildAdmission, error) {
	commands := []seam.ChildCreateCommand{childCommand(parent, identity.StandingAgentID, producerRevision, binding, configRevision, "sibling-one", "first child input"), childCommand(parent, identity.StandingAgentID, producerRevision, binding, configRevision, "sibling-two", "second child input")}
	for i := range commands {
		commands[i].OriginalAttachment = &seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: parentAttachment.AttachmentID, AttachmentRevision: parentAttachment.Revision, ConversationID: parent.ConversationID}
	}
	if err := witnessAtomicRollback(ctx, p, producer, commands[0], 0); err != nil {
		return nil, nil, err
	}
	admissions := make([]seam.ChildAdmission, 0, len(commands))
	for i, command := range commands {
		admission, err := p.store.AdmitChild(ctx, producer, command)
		if err != nil {
			return nil, nil, fmt.Errorf("admit %s: %w", command.Title, err)
		}
		if admission.Attachment == nil || admission.Attachment.AttachmentID == parentAttachment.AttachmentID || admission.Attachment.ConversationID != admission.Child.ConversationID {
			return nil, nil, fmt.Errorf("admit %s did not create an independent child attachment", command.Title)
		}
		if admission.CatalogRevision != producerRevision+int64(i)+1 {
			return nil, nil, fmt.Errorf("child admission did not advance catalog exactly once")
		}
		admissions = append(admissions, admission)
	}
	replayed, err := p.store.AdmitChild(ctx, producer, commands[0])
	if err != nil || !reflect.DeepEqual(replayed, admissions[0]) {
		return nil, nil, fmt.Errorf("same-command replay changed admission: %v", err)
	}
	return commands, admissions, nil
}

func childCommand(parent seam.ConversationCoordinate, actor seam.OpaqueID, producerRevision int64, binding seam.WorkBindingIntent, configRevision uint64, title, text string) seam.ChildCreateCommand {
	return seam.ChildCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: producerRevision, Source: parent, Destination: parent, ChildStandingAgentID: actor, Binding: binding, ExpectedConfigRevision: configRevision, Title: title, Input: seam.TextContent(text)}
}
