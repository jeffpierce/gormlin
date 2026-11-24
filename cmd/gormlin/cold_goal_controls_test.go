package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/goalruntime"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type coldGoalTestPage struct {
	inbound func(string, json.RawMessage)
	replies chan json.RawMessage
}

func (p *coldGoalTestPage) OnPageMessage(handler func(string, json.RawMessage)) { p.inbound = handler }

func (p *coldGoalTestPage) PostToPage(_ seam.ModuleName, kind string, payload any) error {
	if kind != string(bridge.KindReply) {
		return nil
	}
	raw, err := json.Marshal(payload)
	if err == nil {
		p.replies <- raw
	}
	return err
}

func checkColdGoalControls(t *testing.T, w *windowStartup, chat, full bridge.Deps, lan, sibling *websocket.Conn, siblingReady hostReady) func() {
	t.Helper()
	ctx := context.Background()
	store, coordinate := w.goalStore, w.surface.Conversation
	caller := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: chat.Endpoint.PrincipalID, DirectHumanRequest: true}
	create := func(target seam.ConversationCoordinate, who seam.GoalCommandContext) seam.OpaqueID {
		t.Helper()
		spec := seam.GoalSpec{Objective: "retained startup fixture", Target: seam.GoalTarget{StandingAgentID: target.StandingAgentID, Original: target}}
		receipt, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.NewOpaqueID(), Action: seam.GoalCreate, Spec: &spec}, who)
		if err != nil {
			t.Fatal(err)
		}
		return receipt.GoalID
	}
	pauseID := create(coordinate, caller)
	newChat, err := w.store.NewConversation(ctx, seam.NewConversationCommand{
		CatalogActionOwner: seam.CatalogActionOwner{Endpoint: *chat.Endpoint, CommandID: seam.NewOpaqueID()},
	})
	if err != nil {
		t.Fatal(err)
	}
	coordinate = newChat.Conversation
	stopID := create(coordinate, caller)
	const childRun = "cold-goal-child-run"
	at := time.Now().UTC()
	run, err := json.Marshal(map[string]any{
		"run_id": childRun, "title": childRun, "state": "running", "revision": 1, "created_at": at,
		"principal": caller.PrincipalID, "endpoint": chat.Endpoint, "parent": coordinate,
		"goal_id": stopID, "goal_revision": 1,
		"tasks": []any{map[string]any{"id": "task", "state": "pending"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.d.homes.Jobs.Write(jobfiles.Job{ID: childRun, Kind: dag.KindDAG, Title: childRun, State: jobfiles.StateRunning, CreatedAt: at,
		Owner: jobfiles.Owner{ConversationID: string(coordinate.ConversationID), StandingAgentID: string(coordinate.StandingAgentID)}, Body: run}); err != nil {
		t.Fatal(err)
	}
	coordinate.ConversationID = "sibling-conversation"
	siblingID := create(coordinate, caller)
	coordinate = newChat.Conversation
	resumeID := create(coordinate, caller)
	supersededResumeID := create(coordinate, caller)
	foreign := caller
	foreign.PrincipalID = "different-principal"
	coordinate.ConversationID = "foreign-conversation"
	foreignID := create(coordinate, foreign)

	page := &coldGoalTestPage{replies: make(chan json.RawMessage, 4)}
	desktop := bridge.AttachStartup(page, bridge.StartupDeps{Chat: &chat, Log: w.log})
	t.Cleanup(desktop.Close)
	call := func(sock *websocket.Conn, kind bridge.Kind, schema string, req seam.GoalsRequest) bridge.Envelope {
		t.Helper()
		id := string(seam.NewOpaqueID())
		_, body := bridge.OutboundWire(kind, schema, id, req)
		started := time.Now()
		var raw json.RawMessage
		if sock == nil {
			in, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			page.inbound(string(kind), in)
			select {
			case raw = <-page.replies:
			case <-time.After(time.Second):
				t.Fatalf("desktop %s waited for Full Publish", schema)
			}
		} else {
			if err := sock.WriteJSON(map[string]any{"kind": kind, "payload": body}); err != nil {
				t.Fatal(err)
			}
			var frame struct{ Payload json.RawMessage }
			if err := sock.ReadJSON(&frame); err != nil {
				t.Fatal(err)
			}
			raw = frame.Payload
		}
		reply, err := bridge.Decode(string(bridge.KindReply), raw)
		if err != nil || reply.CorrelationID != id {
			t.Fatalf("reply for %s: %s (%v)", id, raw, err)
		}
		t.Logf("before Full Publish: lan=%t schema=%s reply=%s wall=%s", sock != nil, schema, reply.SchemaVersion, time.Since(started))
		return reply
	}
	scope := seam.GoalsRequest{ConversationID: w.surface.Conversation.ConversationID, StandingAgentID: coordinate.StandingAgentID, ThisConversation: true, Projection: seam.GoalReadCurrent, ExcludeCompleted: true}
	for _, sock := range []*websocket.Conn{nil, lan} {
		reply := call(sock, bridge.KindQuery, seam.SchemaGoalsRead, scope)
		var read seam.GoalReadReply
		if err := json.Unmarshal(reply.Payload, &read); err != nil || len(read.Goals) != 1 || read.Goals[0].GoalID != pauseID {
			t.Fatalf("chat-only goal card read: %s (%v)", reply.Payload, err)
		}
	}
	durableState := func(id seam.OpaqueID, want seam.GoalState) {
		t.Helper()
		job, err := w.d.homes.Jobs.Read(string(id))
		if err != nil {
			t.Fatal(err)
		}
		var body struct{ State seam.GoalState }
		if err := json.Unmarshal(job.Body, &body); err != nil || body.State != want {
			t.Fatalf("goal %s durable state = %s, want %s (%v)", id, body.State, want, err)
		}
	}
	control := func(sock *websocket.Conn, action seam.GoalAction, id seam.OpaqueID, state seam.GoalState) {
		t.Helper()
		req := scope
		req.Command = &seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.NewOpaqueID(), Action: action, GoalID: id}
		reply := call(sock, bridge.KindCommand, seam.SchemaGoalsApply, req)
		if state == "" {
			var fault struct{ Code seam.Code }
			if err := json.Unmarshal(reply.Payload, &fault); err != nil || reply.SchemaVersion != bridge.SchemaBridgeError || fault.Code != seam.CodeJobMissing {
				t.Fatalf("wanted typed missing goal: %s (%v)", reply.Payload, err)
			}
			return
		}
		var out seam.GoalCommandOutcome
		if err := json.Unmarshal(reply.Payload, &out); err != nil || out.GoalID != id || out.ReceiptID == "" || out.State != state || out.FollowUpFailure != nil {
			t.Fatalf("wanted saved %s: %s (%v)", state, reply.Payload, err)
		}
		durableState(id, state)
	}
	control(nil, seam.GoalPause, pauseID, seam.GoalPaused)
	control(lan, seam.GoalStop, stopID, seam.GoalStopped)
	savedRun, err := w.d.homes.Jobs.ReadActiveExact(childRun)
	var fence struct {
		StopRequested bool `json:"stop_requested"`
	}
	if err != nil || json.Unmarshal(savedRun.Body, &fence) != nil || !fence.StopRequested {
		t.Fatalf("early Goal Stop did not fence its retained DAG run: %s (%v)", savedRun.Body, err)
	}
	control(lan, seam.GoalStop, "missing-goal", "")
	control(nil, seam.GoalStop, foreignID, "")
	durableState(foreignID, seam.GoalActive)
	foreignRead := scope
	foreignRead.GoalID, foreignRead.ThisConversation = foreignID, false
	reply := call(lan, bridge.KindQuery, seam.SchemaGoalsRead, foreignRead)
	var read seam.GoalReadReply
	if err := json.Unmarshal(reply.Payload, &read); err != nil || len(read.Goals) != 0 {
		t.Fatalf("foreign goal visible to the LAN principal: %s (%v)", reply.Payload, err)
	}
	control(nil, seam.GoalPause, resumeID, seam.GoalPaused)
	control(lan, seam.GoalResume, resumeID, seam.GoalActive)
	control(lan, seam.GoalPause, supersededResumeID, seam.GoalPaused)
	control(lan, seam.GoalResume, supersededResumeID, seam.GoalActive)
	control(nil, seam.GoalPause, supersededResumeID, seam.GoalPaused)
	checkRemoteSavedChat(t, sibling, siblingReady)
	if desktop.Depth() != 0 {
		t.Fatalf("early goal requests entered desktop startup backlog: %d", desktop.Depth())
	}
	if _, err := store.MarkInterruptedAtBoot(goals.PreviousExit{Known: true, Clean: true}); err != nil {
		t.Fatal(err)
	}
	full.Endpoint = chat.Endpoint
	runtime := full.GoalAuthority.(*goalruntime.Runtime)
	var resumeCalls int
	runtime.SetCommandKickoff(func(kickoffCtx context.Context, rc seam.GoalReceipt, scope seam.GoalCommandContext) error {
		if rc.GoalID != resumeID || rc.Action != seam.GoalResume || scope.PrincipalID != caller.PrincipalID {
			t.Fatalf("unexpected deferred control: %+v (%+v)", rc, scope)
		}
		resumeCalls++
		return runtime.ResumeKickoff(kickoffCtx, w.ctx, w.store, rc, scope, func(context.Context, seam.GoalTarget) (seam.RouteModelCoordinate, uint64, error) {
			return seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{
				AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", RouteGeneration: 1,
				CredentialReference: "credential", CredentialGeneration: 1, ConfigurationRevision: 1,
				BillingLaneID: "lane", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary, ExplicitUnverified: true,
			}, ObservationProvenance: seam.RouteModelObservationUnavailable}, 1, nil
		})
	})
	if _, err := desktop.Publish(full); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		durableState(pauseID, seam.GoalPaused)
		durableState(stopID, seam.GoalStopped)
		candidates, err := store.DueCheckIns(ctx, time.Now(), seam.GoalCheckInInterval)
		if err != nil {
			t.Fatal(err)
		}
		var siblingDue bool
		for _, candidate := range candidates {
			switch candidate.GoalID {
			case pauseID, stopID, supersededResumeID:
				t.Fatalf("controlled goal enrolled for recovery: %+v", candidate)
			case siblingID:
				siblingDue = candidate.HostRestart
			}
		}
		if !siblingDue {
			t.Fatal("active sibling lost its restart continuation")
		}
		// Drive the normal check-in owner only after full publication. The
		// retained sibling is observed independently above.
		siblingWait := errors.New("leave unrelated restart continuations waiting")
		selectRoute := func(context.Context, seam.GoalTarget) (seam.RouteModelCoordinate, uint64, error) {
			return seam.RouteModelCoordinate{}, 0, siblingWait
		}
		for i := 0; i < 2; i++ {
			_, err := runtime.CheckInOnParkedGoals(ctx, w.ctx, w.store, seam.GoalCheckInInterval, selectRoute)
			wakes, readErr := w.store.ReadPendingWakes(ctx, newChat.Conversation.StandingAgentID, newChat.Conversation.ConversationID, 0, 10)
			if !errors.Is(err, siblingWait) || resumeCalls != 1 || readErr != nil || len(wakes.Wakes) != 1 {
				t.Fatalf("pass %d Resume kickoffs = %d, saved wakes = %d, errors = %v / %v", i, resumeCalls, len(wakes.Wakes), err, readErr)
			}
		}
		t.Log("after Full Publish: controlled goals absent from restart check-in candidates, active sibling due")
	}
}
