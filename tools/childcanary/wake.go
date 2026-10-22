package main

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func wakeCreate(ctx context.Context, root string, r receipt) (receipt, error) {
	state, err := readState(root)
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
		return r, errors.New("wake create ledger identity changed")
	}
	p.store.SetWorkBindingValidator(p.authority.ValidateWorkBinding)
	snapshot := p.authority.Current()
	if snapshot.Config.Providers == nil {
		return r, errors.New("wake configuration has no provider state")
	}
	binding, configRevision, err := bindingIntent(*snapshot.Config.Providers)
	if err != nil {
		return r, err
	}
	if binding != state.Binding || configRevision != state.ConfigRevision {
		return r, errors.New("wake binding changed before wake phase")
	}
	lifetime, cancel := context.WithCancel(ctx)
	defer cancel()

	// Each source is a durable catalog receipt. The first is the original New
	// receipt; the second is a fresh Resume receipt for the same parent.
	endpointA, err := p.store.OpenEndpoint(ctx, seam.NewOpaqueID())
	if err != nil {
		return r, err
	}
	resumedA, err := p.store.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: endpointA}, ConversationID: state.Parent.Conversation.ConversationID})
	if err != nil || resumedA.Attachment == nil {
		return r, fmt.Errorf("open first wake attachment: %w", err)
	}
	endpointB, err := p.store.OpenEndpoint(ctx, seam.NewOpaqueID())
	if err != nil {
		return r, err
	}
	resumedB, err := p.store.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: endpointB}, ConversationID: state.Parent.Conversation.ConversationID})
	if err != nil || resumedB.Attachment == nil {
		return r, fmt.Errorf("open second wake attachment: %w", err)
	}
	parent := resumedA.Conversation
	first := wakeProducerState{HasOriginalAttachment: true, Identity: state.Producer, Revision: state.ProducerRev, Attachment: attachmentCoordinate(endpointA, *resumedA.Attachment), Endpoint: endpointA}
	second := wakeProducerState{Identity: seam.WorkProducerIdentity{Kind: "conversation.resume.receipt", ResourceID: resumedB.ReceiptID, PrincipalID: endpointB.PrincipalID, StandingAgentID: parent.StandingAgentID, ConversationID: parent.ConversationID}, Revision: resumedB.CatalogRevision, Attachment: attachmentCoordinate(endpointB, *resumedB.Attachment), Endpoint: endpointB}
	firstProducer, err := producerFor(p, lifetime, first.Identity, first.Revision)
	if err != nil {
		return r, err
	}
	secondProducer, err := producerFor(p, lifetime, second.Identity, second.Revision)
	if err != nil {
		return r, err
	}
	commands := []seam.WakeCreateCommand{wakeCommand(parent, first, binding, configRevision, "wake-one", "first durable wake"), wakeCommand(parent, second, binding, configRevision, "wake-two", "second durable wake")}
	// The second source exercises trusted non-page admission with no GUI attachment.
	commands[1].OriginalAttachment = nil
	if err := witnessWakeRollback(ctx, p, firstProducer, commands[0]); err != nil {
		return r, err
	}
	if err := witnessWakeRollbackFrame(ctx, p, firstProducer, commands[0]); err != nil {
		return r, err
	}
	producers := []*conversation.WorkProducer{firstProducer, secondProducer}
	admissions := make([]seam.WakeAdmission, 0, len(commands))
	for i, command := range commands {
		admission, err := p.store.AdmitWake(ctx, producers[i], command)
		if err != nil {
			return r, fmt.Errorf("admit wake %d: %w", i, err)
		}
		if admission.Destination != parent || admission.WakeSequence != int64(i+1) || admission.Frame.ConversationID != parent.ConversationID {
			return r, fmt.Errorf("wake %d has wrong destination or sequence: got destination=%+v sequence=%d frame_conversation=%s want destination=%+v sequence=%d frame_conversation=%s", i, admission.Destination, admission.WakeSequence, admission.Frame.ConversationID, parent, i+1, parent.ConversationID)
		}
		admissions = append(admissions, admission)
	}
	for i, command := range commands {
		replay, err := p.store.AdmitWake(ctx, producers[i], command)
		if err != nil || !reflect.DeepEqual(replay, admissions[i]) {
			return r, fmt.Errorf("wake %d replay changed or refused: %v", i, err)
		}
	}
	if err := exerciseWakeRefusals(ctx, p, firstProducer, commands[0]); err != nil {
		return r, err
	}
	if err := observePendingWakes(ctx, p, parent, admissions, commands); err != nil {
		return r, err
	}
	if err := observeWakeFrames(ctx, p, first.Attachment, admissions); err != nil {
		return r, err
	}
	catalog, err := p.store.QueryConversations(ctx, seam.ConversationCatalogQuery{Limit: 100})
	if err != nil {
		return r, err
	}
	if catalog.StandingRoute.Target != parent || catalog.Revision != resumedA.CatalogRevision {
		return r, errors.New("wake admission changed Main or catalog revision")
	}
	if err := detachWakeAndPromote(ctx, p, endpointA, resumedA); err != nil {
		return r, err
	}
	if err := p.store.CloseEndpoint(ctx, endpointA); err != nil {
		return r, err
	}
	if err := p.store.CloseEndpoint(ctx, endpointB); err != nil {
		return r, err
	}
	wakeState := savedWakeState{LedgerIdentity: p.ledger.Identity(), Parent: resumedA, Binding: binding, ConfigRevision: configRevision, Producers: []wakeProducerState{first, second}, Commands: commands, Admissions: admissions}
	if err := writeWakeState(root, wakeState); err != nil {
		return r, err
	}
	if err := observeStoredWakes(ctx, p, wakeState, false); err != nil {
		return r, err
	}
	if err := p.close(); err != nil {
		return r, err
	}
	p = nil
	r.Parent = string(parent.ConversationID)
	for _, admission := range admissions {
		r.Admissions = append(r.Admissions, string(admission.ReceiptID))
	}
	r.Outcomes["wake-admission"] = "two-receipt-backed-wakes-one-without-GUI-attachment-ordered-and-pending"
	r.Outcomes["wake-replay"] = "exact-replay-immutable-changed-input-refused"
	r.Outcomes["wake-rollback"] = "pending-and-frame-faults-retained-and-fully-rolled-back"
	r.Outcomes["wake-frame"] = "canonical-frames-fanout-and-pagination-observed"
	r.Outcomes["wake-detach"] = "Main-movement-and-detach-preserved-parent"
	r.Outcomes["provider-effect"] = "zero-dispatch-operations-and-messages"
	return r, nil
}

func detachWakeAndPromote(ctx context.Context, p *profile, endpoint seam.SurfaceEndpoint, parent seam.ConversationMutation) error {
	if parent.Attachment == nil {
		return errors.New("wake parent attachment missing")
	}
	if _, err := p.store.DetachConversation(ctx, seam.DetachConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: endpoint}, AttachmentID: parent.Attachment.AttachmentID, ExpectedAttachmentRevision: parent.Attachment.Revision}); err != nil {
		return fmt.Errorf("detach wake parent: %w", err)
	}
	route, err := p.store.EnsureStandingRoute(ctx)
	if err != nil {
		return err
	}
	disposable, err := p.store.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: endpoint}, StandingRouteID: route.RouteID, ExpectedRouteRevision: route.Revision, Title: "Wake canary route mover"})
	if err != nil {
		return fmt.Errorf("move wake Main: %w", err)
	}
	if _, err = p.store.PromoteConversation(ctx, seam.PromoteConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: endpoint}, StandingRouteID: disposable.StandingRoute.RouteID, ExpectedRouteRevision: disposable.StandingRoute.Revision, ConversationID: parent.Conversation.ConversationID, ExpectedHeadID: parent.Conversation.HeadID, ExpectedConversationGeneration: parent.Conversation.Generation}); err != nil {
		return fmt.Errorf("promote wake parent: %w", err)
	}
	return nil
}

func wakeCommand(parent seam.ConversationCoordinate, producer wakeProducerState, binding seam.WorkBindingIntent, revision uint64, id, text string) seam.WakeCreateCommand {
	return seam.WakeCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: producer.Revision, Source: parent, Destination: parent, Binding: binding, ExpectedConfigRevision: revision, Input: seam.TextContent(text), OriginalAttachment: &producer.Attachment}
}

func attachmentCoordinate(endpoint seam.SurfaceEndpoint, attachment seam.ConversationAttachment) seam.AttachmentCoordinate {
	return seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: attachment.AttachmentID, AttachmentRevision: attachment.Revision, ConversationID: attachment.ConversationID}
}

func exerciseWakeRefusals(ctx context.Context, p *profile, producer *conversation.WorkProducer, command seam.WakeCreateCommand) error {
	changed := command
	changed.Input = seam.TextContent("changed wake replay")
	if err := expectRefusalCode(func() error { _, err := p.store.AdmitWake(ctx, producer, changed); return err }, "changed wake replay", seam.CodeConversationActionConflict); err != nil {
		return err
	}
	stale := command
	stale.CommandID = seam.NewOpaqueID()
	stale.Source.HeadID = seam.NewOpaqueID()
	if err := expectRefusalCode(func() error { _, err := p.store.AdmitWake(ctx, producer, stale); return err }, "stale wake source", seam.CodeGenerationStale); err != nil {
		return err
	}
	changedEndpoint := command
	attachment := *changedEndpoint.OriginalAttachment
	attachment.Endpoint.HostID = seam.NewOpaqueID()
	changedEndpoint.OriginalAttachment = &attachment
	return expectRefusalCode(func() error { _, err := p.store.AdmitWake(ctx, producer, changedEndpoint); return err }, "changed wake endpoint", seam.CodeConversationActionConflict)
}
