package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/lanui"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (v *remoteView) serveViewer(ctx context.Context, ch *lanui.SocketPageChannel) (result error) {
	started := time.Now()
	defer func() { result = errors.Join(result, ch.Close()) }()
	endpoint, opened, err := v.w.store.OpenViewerStartup(ctx, v.w.surface.Endpoint)
	if err != nil {
		return fmt.Errorf("open viewer saved chat: %w", err)
	}
	defer func() {
		if err := v.w.store.CloseEndpoint(context.Background(), endpoint); err != nil {
			result = errors.Join(result, fmt.Errorf("close viewer endpoint %s: %w", endpoint.EndpointID, err))
		}
	}()
	if opened.Attachment == nil {
		return errors.New("viewer startup returned no attachment")
	}
	full := v.normalViewerDeps()
	var viewer *bridge.ViewerSession
	phase := "full"
	if full == nil {
		phase = "saved_chat"
		early := bridge.Deps{ChatOnly: true, Endpoint: &endpoint, Conversations: v.w.store, Journal: newPhoneJournal(v.w.store, v.w.log),
			Lanes: v.w.lanes, Log: v.w.log, StartupDAG: v.w.startupDAGOwner, GoalAuthority: v.w.startupGoalAuthority(),
			StartupRecoveryStop: v.w.startupRecoveryStopOwner}
		if v.w.jobs != nil {
			early.Jobs = v.w.jobs
		}
		ready := readyForViewer(*v.w.chatReady, endpoint, opened)
		viewer, err = bridge.NewStartupViewerSession(ch, early, ready)
	} else {
		deps, ready := full.forViewer(endpoint, opened)
		viewer, err = bridge.NewViewerSession(ch, deps, ready, deps.StateFanout)
	}
	if err != nil {
		return fmt.Errorf("create %s viewer session: %w", phase, err)
	}
	defer func() { result = errors.Join(result, viewer.Retire(context.Background())) }()
	if err = viewer.Start(); err != nil {
		return fmt.Errorf("start %s viewer session: %w", phase, err)
	}
	target := opened.Conversation.ConversationID
	v.w.log.Info("remote viewer connected", "module", "bridge", "receipt", true, "endpoint", endpoint.EndpointID,
		"conversation_id", target, "phase", phase, "setup_ms", time.Since(started).Milliseconds(),
		"ms_since_process_start", bootClock.sinceProcessStart().Milliseconds())

	if full == nil {
		lifetime, stop := context.WithCancel(ctx)
		promoted := make(chan error, 1)
		go func() {
			err := v.promoteViewer(lifetime, viewer, endpoint, opened)
			if err != nil {
				err = errors.Join(err, ch.Close())
			}
			promoted <- err
		}()
		result = ch.Serve(lifetime)
		stop()
		promoteErr := <-promoted
		if promoteErr != nil {
			return errors.Join(result, promoteErr)
		}
	} else {
		result = ch.Serve(ctx)
	}
	if lanui.IsViewerDisconnect(result) {
		v.w.log.Info("remote viewer disconnected", "module", "bridge", "endpoint", endpoint.EndpointID, "conversation_id", target)
		return nil
	}
	return result
}

func (v *remoteView) promoteViewer(ctx context.Context, viewer *bridge.ViewerSession, endpoint seam.SurfaceEndpoint, opened seam.ConversationMutation) error {
	select {
	case <-ctx.Done():
		return nil
	case <-v.ctx.Done():
		return nil
	case <-v.published:
	}
	if ctx.Err() != nil || v.ctx.Err() != nil {
		return nil
	}
	deps, ready := v.normalViewerDeps().forViewer(endpoint, opened)
	if err := viewer.Publish(deps, ready, deps.StateFanout); err != nil {
		if ctx.Err() != nil || v.ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("publish normal ownership to viewer %s: %w", endpoint.EndpointID, err)
	}
	return nil
}

func (full *remoteViewerDeps) forViewer(endpoint seam.SurfaceEndpoint, opened seam.ConversationMutation) (bridge.Deps, hostReady) {
	deps := full.deps
	deps.Endpoint = &endpoint
	deps.SurfaceKind = "phone"
	deps.ChatFirstPaint = nil
	deps.Journal = newPhoneJournal(deps.Journal, deps.Log)
	return deps, readyForViewer(full.ready, endpoint, opened)
}

func readyForViewer(ready hostReady, endpoint seam.SurfaceEndpoint, opened seam.ConversationMutation) hostReady {
	ready.Endpoint = &endpoint
	ready.StandingRoute = &opened.StandingRoute
	ready.Attachment = opened.Attachment
	ready.Standing = hostReadyStanding{
		StandingAgentID: string(opened.Conversation.StandingAgentID),
		ConversationID:  string(opened.Conversation.ConversationID),
		HeadID:          string(opened.Conversation.HeadID),
		Generation:      opened.Conversation.Generation,
	}
	return ready
}
