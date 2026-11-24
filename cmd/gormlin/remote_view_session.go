package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/hostprocess"
	"github.com/jeffpierce/gormlin/internal/lanui"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (v *remoteView) serveViewer(ctx context.Context, ch *lanui.SocketPageChannel, full *remoteViewerDeps) (result error) {
	endpoint, err := v.w.store.OpenEndpoint(ctx, seam.NewOpaqueID())
	if err != nil {
		_ = ch.Close()
		return fmt.Errorf("open viewer endpoint: %w", err)
	}
	defer func() {
		if err := v.w.store.CloseEndpoint(context.Background(), endpoint); err != nil {
			result = errors.Join(result, fmt.Errorf("close viewer endpoint %s: %w", endpoint.EndpointID, err))
		}
	}()
	identity, err := hostprocess.Current(ctx)
	if err != nil {
		_ = ch.Close()
		return fmt.Errorf("viewer process identity: %w", err)
	}
	if err = v.w.store.RegisterEndpointProcess(ctx, endpoint, identity); err != nil {
		_ = ch.Close()
		return fmt.Errorf("register viewer process: %w", err)
	}
	if _, err = v.w.store.BindViewerConversationWindow(ctx, endpoint); err != nil {
		_ = ch.Close()
		return fmt.Errorf("bind viewer window: %w", err)
	}
	desktop, err := v.w.store.ReadWindowConversationState(ctx, v.w.surface.Endpoint)
	if err != nil {
		_ = ch.Close()
		return fmt.Errorf("read desktop conversation window: %w", err)
	}
	var target seam.OpaqueID
	if desktop.ActiveConversationID != nil {
		target = *desktop.ActiveConversationID
	}
	if target == "" {
		route, routeErr := v.w.store.EnsureStandingRoute(ctx)
		if routeErr != nil {
			_ = ch.Close()
			return fmt.Errorf("viewer standing route: %w", routeErr)
		}
		target = route.Target.ConversationID
	}
	opened, err := v.w.store.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: endpoint}, ConversationID: target})
	if err != nil {
		_ = ch.Close()
		return fmt.Errorf("resume viewer conversation: %w", err)
	}
	if opened.Attachment == nil {
		_ = ch.Close()
		return errors.New("viewer resume returned no attachment")
	}
	ready := full.ready
	ready.Endpoint = &endpoint
	ready.StandingRoute = &opened.StandingRoute
	ready.Attachment = opened.Attachment
	ready.Standing = hostReadyStanding{
		StandingAgentID: string(opened.Conversation.StandingAgentID),
		ConversationID:  string(opened.Conversation.ConversationID),
		HeadID:          string(opened.Conversation.HeadID),
		Generation:      opened.Conversation.Generation,
	}
	deps := full.deps
	deps.Endpoint = &endpoint
	deps.ChatFirstPaint = nil // A remote viewer never releases the desktop browser gate.
	viewer, err := bridge.NewViewerSession(ch, deps, ready, deps.StateFanout)
	if err != nil {
		_ = ch.Close()
		return fmt.Errorf("create viewer session: %w", err)
	}
	defer func() { result = errors.Join(result, viewer.Retire(context.Background())) }()
	if err = viewer.Start(); err != nil {
		return fmt.Errorf("start viewer session: %w", err)
	}
	v.w.log.Info("remote viewer connected", "module", "bridge", "receipt", true, "endpoint", endpoint.EndpointID, "conversation_id", target,
		"ms_since_process_start", bootClock.sinceProcessStart().Milliseconds())
	result = ch.Serve(ctx)
	if lanui.IsViewerDisconnect(result) {
		v.w.log.Info("remote viewer disconnected", "module", "bridge", "endpoint", endpoint.EndpointID, "conversation_id", target)
		return nil
	}
	return result
}
