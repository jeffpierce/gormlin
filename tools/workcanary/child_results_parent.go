package main

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func finalizeChildResultParent(ctx context.Context, p *profile, current seam.Transcript, parent seam.ConversationMutation, fresh *seam.AttachmentCoordinate, cmd seam.ChildResultPublishCommand, pub seam.ChildResultPublication, out *savedChildResults) error {
	before, err := p.store.LoadTranscript(ctx, current.Conversation.ConversationID)
	if err != nil {
		return err
	}
	successor, err := p.store.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: p.endpoint}, StandingRouteID: parent.StandingRoute.RouteID, ExpectedRouteRevision: parent.StandingRoute.Revision, Title: "workcanary successor"})
	if err != nil || successor.Conversation.ConversationID == current.Conversation.ConversationID {
		return errors.New("child-result witness could not create a distinct main successor")
	}
	after, err := p.store.LoadTranscript(ctx, current.Conversation.ConversationID)
	if err != nil || after.Conversation != before.Conversation || len(after.Entries) != len(before.Entries) {
		return errors.New("main movement retargeted or changed the published parent")
	}
	successorTranscript, err := p.store.LoadTranscript(ctx, successor.Conversation.ConversationID)
	if err != nil || len(successorTranscript.Entries) != 0 {
		return errors.New("new main successor inherited the child-result parent turn")
	}
	route, err := p.store.EnsureStandingRoute(ctx)
	if err != nil || route.Target.ConversationID != successor.Conversation.ConversationID {
		return errors.New("Main did not select the distinct successor")
	}
	out.Receipt.AckLeftWakePending = true
	out.Receipt.MainMoved = true
	out.Receipt.SuccessorConversationID = successor.Conversation.ConversationID
	out.Successor = successor.Conversation
	out.PublicationEndpoint = fresh.Endpoint
	out.PublicationAttachment = fresh
	out.PublicationCommand, out.Publication = cmd, pub
	return nil
}

func verifyChildResultSuccessor(ctx context.Context, p *profile, successor seam.ConversationCoordinate) error {
	view, err := p.store.LoadTranscript(ctx, successor.ConversationID)
	if err != nil || conversationCoordinate(view.Conversation) != successor || len(view.Entries) != 0 {
		return errors.New("main successor changed after the published parent wake")
	}
	return nil
}
