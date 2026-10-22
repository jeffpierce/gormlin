package main

import (
	"context"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/hostprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
	"time"
)

type conversationSurface struct {
	Endpoint     seam.SurfaceEndpoint
	Route        seam.StandingRoute
	Attachment   seam.ConversationAttachment
	Conversation seam.ConversationCoordinate
}

func openConversationSurface(ctx context.Context, store seam.ConversationCatalogStore, mode string) (conversationSurface, error) {
	var surface conversationSurface
	route, err := store.EnsureStandingRoute(ctx)
	if err != nil {
		return surface, err
	}
	endpoint, err := store.OpenEndpoint(ctx, seam.NewOpaqueID())
	if err != nil {
		return surface, err
	}
	if registrar, ok := store.(interface {
		RegisterEndpointProcess(context.Context, seam.SurfaceEndpoint, seam.HostProcessIdentity) error
	}); ok {
		identity, identityErr := hostprocess.Current(ctx)
		if identityErr != nil {
			closeConversationSurface(store, endpoint)
			return surface, identityErr
		}
		if err := registrar.RegisterEndpointProcess(ctx, endpoint, identity); err != nil {
			closeConversationSurface(store, endpoint)
			return surface, err
		}
	}
	windowState, ok := store.(seam.ConversationWindowStateStore)
	if !ok {
		closeConversationSurface(store, endpoint)
		return surface, fmt.Errorf("conversation window state authority is unavailable")
	}
	savedWindow, err := windowState.BindPrimaryConversationWindow(ctx, endpoint)
	if err != nil {
		closeConversationSurface(store, endpoint)
		return surface, fmt.Errorf("bind primary conversation window: %w", err)
	}
	var opened seam.ConversationMutation
	if mode == "manual" {
		opened, err = store.NewConversation(ctx, seam.NewConversationCommand{
			CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: endpoint},
			StandingRouteID:    route.RouteID, ExpectedRouteRevision: route.Revision, Title: "New conversation",
		})
	} else {
		opened, err = store.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: endpoint}, ConversationID: route.Target.ConversationID})
	}
	if err != nil {
		closeConversationSurface(store, endpoint)
		return surface, err
	}
	if mode == "manual" {
		if opened.Attachment == nil {
			closeConversationSurface(store, endpoint)
			return surface, fmt.Errorf("manual startup returned no conversation attachment")
		}
		tabs := append([]seam.WindowConversationTab(nil), savedWindow.Tabs...)
		tabs = append(tabs, seam.WindowConversationTab{ConversationID: opened.Conversation.ConversationID,
			AttachmentID: opened.Attachment.AttachmentID, AttachmentRevision: opened.Attachment.Revision})
		active := opened.Conversation.ConversationID
		_, err = windowState.SetWindowConversationState(ctx, endpoint, seam.WindowConversationStateCommand{
			CommandID: seam.NewOpaqueID(), ExpectedRevision: savedWindow.Revision,
			Tabs: tabs, ActiveConversationID: &active,
		})
		if err != nil {
			closeConversationSurface(store, endpoint)
			return surface, fmt.Errorf("save manual startup conversation tab: %w", err)
		}
	}
	surface.Endpoint, surface.Route, surface.Attachment = endpoint, opened.StandingRoute, *opened.Attachment
	surface.Conversation = opened.Conversation
	return surface, nil
}

func closeConversationSurface(store seam.ConversationCatalogStore, endpoint seam.SurfaceEndpoint) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = store.CloseEndpoint(ctx, endpoint)
}
