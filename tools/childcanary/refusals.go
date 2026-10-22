package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func exerciseRefusals(ctx context.Context, p *profile, producer *conversation.WorkProducer, parent seam.ConversationCoordinate, identity seam.WorkProducerIdentity, producerRevision int64, binding seam.WorkBindingIntent, configRevision uint64, commands []seam.ChildCreateCommand, wantChildren int) error {
	changed := commands[0]
	changed.Input = seam.TextContent("changed replay input")
	if err := expectRefusalCode(func() error { _, err := p.store.AdmitChild(ctx, producer, changed); return err }, "changed replay", seam.CodeConversationActionConflict); err != nil {
		return err
	}
	changedEndpoint := commands[0]
	attachment := *changedEndpoint.OriginalAttachment
	attachment.Endpoint.HostID = seam.NewOpaqueID()
	changedEndpoint.OriginalAttachment = &attachment
	if err := expectRefusalCode(func() error { _, err := p.store.AdmitChild(ctx, producer, changedEndpoint); return err }, "changed host endpoint", seam.CodeConversationActionConflict); err != nil {
		return err
	}
	wrongRevision := commands[0]
	wrongRevision.CommandID = seam.NewOpaqueID()
	wrongRevision.ProducerRevision++
	if err := expectRefusalCode(func() error { _, err := p.store.AdmitChild(ctx, producer, wrongRevision); return err }, "producer revision", seam.CodeRouteUnavailable); err != nil {
		return err
	}
	if err := expectRefusalCode(func() error { _, err := p.store.AdmitChild(ctx, &conversation.WorkProducer{}, commands[0]); return err }, "zero producer", seam.CodeRouteUnavailable); err != nil {
		return err
	}
	foreignStore := conversation.NewStore(p.ledger, p.log)
	foreignProducer, err := foreignStore.NewWorkProducer(ctx, identity, parentResourceValidator)
	if err != nil {
		return err
	}
	if err := expectRefusalCode(func() error { _, err := p.store.AdmitChild(ctx, foreignProducer, commands[0]); return err }, "foreign store producer", seam.CodeRouteUnavailable); err != nil {
		return err
	}
	stale := childCommand(parent, identity.StandingAgentID, producerRevision, binding, configRevision, "stale-coordinate", "stale source")
	stale.Source.HeadID = seam.NewOpaqueID()
	if err := expectRefusalCode(func() error { _, err := p.store.AdmitChild(ctx, producer, stale); return err }, "stale coordinate", seam.CodeGenerationStale); err != nil {
		return err
	}
	missing := childCommand(parent, seam.NewOpaqueID(), producerRevision, binding, configRevision, "missing-actor", "missing actor")
	if err := expectRefusalCode(func() error { _, err := p.store.AdmitChild(ctx, producer, missing); return err }, "missing actor", seam.CodeConversationMissing); err != nil {
		return err
	}
	badBinding := childCommand(parent, identity.StandingAgentID, producerRevision, binding, configRevision, "binding-mismatch", "binding mismatch")
	badBinding.Binding.VendorModelID = "childcanary-invalid-model"
	if err := expectRefusalCode(func() error { _, err := p.store.AdmitChild(ctx, producer, badBinding); return err }, "binding mismatch", seam.CodeConfigInvalid); err != nil {
		return err
	}
	badConfig := childCommand(parent, identity.StandingAgentID, producerRevision, binding, configRevision+1, "config-stale", "config stale")
	if err := expectRefusalCode(func() error { _, err := p.store.AdmitChild(ctx, producer, badConfig); return err }, "stale config", seam.CodeConfigStale); err != nil {
		return err
	}
	if err := expectRefusalCode(func() error { _, err := p.store.AdmitChild(ctx, nil, commands[0]); return err }, "nil producer", seam.CodeRouteUnavailable); err != nil {
		return err
	}
	var zero conversation.WorkProducer
	if err := expectRefusalCode(func() error { _, err := p.store.AdmitChild(ctx, &zero, commands[0]); return err }, "zero producer", seam.CodeRouteUnavailable); err != nil {
		return err
	}
	endedLifetime, end := context.WithCancel(ctx)
	ended, err := producerFor(p, endedLifetime, identity, producerRevision)
	if err != nil {
		end()
		return err
	}
	end()
	if err := expectRefusalCode(func() error { _, err := p.store.AdmitChild(ctx, ended, commands[0]); return err }, "ended producer", seam.CodeRouteUnavailable); err != nil {
		return err
	}
	catalog, err := p.store.QueryConversations(ctx, seam.ConversationCatalogQuery{Limit: 100})
	if err != nil {
		return err
	}
	children := 0
	for _, row := range catalog.Conversations {
		if row.ParentConversationID != nil && *row.ParentConversationID == parent.ConversationID {
			children++
		}
	}
	if children != wantChildren {
		return fmt.Errorf("refusal changed child count: got %d want %d", children, wantChildren)
	}
	return nil
}

func expectRefusalCode(call func() error, label string, want seam.Code) error {
	err := call()
	if err == nil {
		return fmt.Errorf("%s unexpectedly accepted", label)
	}
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != want {
		return fmt.Errorf("%s refused with %T %v; want typed code %s", label, err, err, want)
	}
	return nil
}

func detachAndPromote(ctx context.Context, p *profile, endpoint seam.SurfaceEndpoint, route seam.StandingRoute, parent seam.ConversationMutation) error {
	if parent.Attachment == nil {
		return errors.New("parent attachment missing")
	}
	if _, err := p.store.DetachConversation(ctx, seam.DetachConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: endpoint}, AttachmentID: parent.Attachment.AttachmentID, ExpectedAttachmentRevision: parent.Attachment.Revision}); err != nil {
		return fmt.Errorf("detach parent: %w", err)
	}
	current, err := p.store.EnsureStandingRoute(ctx)
	if err != nil {
		return err
	}
	disposable, err := p.store.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: endpoint}, StandingRouteID: current.RouteID, ExpectedRouteRevision: current.Revision, Title: "Child canary route mover"})
	if err != nil {
		return fmt.Errorf("move Main: %w", err)
	}
	_, err = p.store.PromoteConversation(ctx, seam.PromoteConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: endpoint}, StandingRouteID: disposable.StandingRoute.RouteID, ExpectedRouteRevision: disposable.StandingRoute.Revision, ConversationID: parent.Conversation.ConversationID, ExpectedHeadID: parent.Conversation.HeadID, ExpectedConversationGeneration: parent.Conversation.Generation})
	if err != nil {
		return fmt.Errorf("promote original parent: %w", err)
	}
	if route.Target.ConversationID == parent.Conversation.ConversationID {
		return errors.New("parent unexpectedly started as Main")
	}
	return nil
}
