package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/diaghost"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Regression for losing a valid startup backlog at the bounded-lane join, and
// for keeping the early owners independent of it. A read that cannot run yet is
// kept and answered after Publish; it is not answered early and not dropped.
func TestStartupSessionQueuesReadsAndKeepsEarlyOwnersLive(t *testing.T) {
	page := &startupPage{}
	lanes := NewLanes(nil)
	defer func() { _ = lanes.Close(context.Background()) }()
	host := diaghost.New(diag.NewRing(), "session", "")
	windowCalls := 0
	gate := AttachStartup(page, StartupDeps{Lanes: lanes, HostDiagnostics: host,
		WindowControl: func(string) (string, error) { windowCalls++; return "maximized", nil }})
	for i := 0; i < 128; i++ {
		page.invoke("query", rawEnvelope(t, SchemaTranscriptLoad, fmt.Sprintf("queued-%03d", i), map[string]any{"conversation_id": "conv"}))
	}
	if gate.Depth() != 128 || len(page.snapshot()) != 0 {
		t.Fatal("valid reads were not retained before readiness")
	}
	page.invoke("query", rawEnvelope(t, SchemaHostDiagnostics, "early-diagnostics", map[string]any{}))
	page.invoke("command", rawEnvelope(t, SchemaWindowControl, "early-window", map[string]any{"action": WindowActionMaximize}))
	waitStartup(t, page, 2)
	if windowCalls != 1 || gate.Depth() != 128 {
		t.Fatal("early owners did not stay independent of startup work")
	}
	normal := startupNormalDeps(lanes, &fakeAuthority{})
	normal.Store = &fakeStore{transcripts: map[seam.OpaqueID]seam.Transcript{"conv": {Conversation: seam.Conversation{ConversationID: "conv"}}}}
	normal.HostDiagnostics = host
	if _, err := gate.Publish(normal); err != nil {
		t.Fatal(err)
	}
	posts := waitStartup(t, page, 130)
	delivered := map[string]bool{}
	for _, post := range posts {
		view := decodeReply(t, post)
		if post.kind != "reply" {
			t.Fatalf("startup request ended as %s for %s", post.kind, view.Corr)
		}
		if delivered[view.Corr] {
			t.Fatalf("duplicate reply for %s", view.Corr)
		}
		delivered[view.Corr] = true
	}
	for i := 0; i < 128; i++ {
		if !delivered[fmt.Sprintf("queued-%03d", i)] {
			t.Fatal("queued request lost")
		}
	}
	if page.registrations != 1 {
		t.Fatal("page handler was registered more than once")
	}
	if gate.Depth() != 0 {
		t.Fatalf("queue not empty after Publish: %d", gate.Depth())
	}
	gate.Close()
}

func TestStartupSessionCloseCancelsRetainedRequest(t *testing.T) {
	page := &startupPage{}
	gate := AttachStartup(page, StartupDeps{})
	page.invoke("query", rawEnvelope(t, SchemaTranscriptLoad, "pending", map[string]any{"conversation_id": "conv"}))
	gate.Close()
	posts := waitStartup(t, page, 1)
	failure, ok := posts[0].payload.(errorPayload)
	if !ok || failure.Error.Code != seam.CodeCancelled {
		t.Fatalf("close result=%#v", posts[0])
	}
	if gate.Depth() != 0 {
		t.Fatal("closed queue retained request bytes")
	}
}

// A Stop, cancel or background press before Publish is answered at once and never
// waits behind the queue: nothing of this host is running yet.
func TestStartupControlBeforePublishAnswersAtOnce(t *testing.T) {
	page := &startupPage{}
	gate := AttachStartup(page, StartupDeps{})
	defer gate.Close()
	for i := 0; i < 3; i++ {
		page.invoke("query", rawEnvelope(t, SchemaTranscriptLoad, fmt.Sprintf("read-%d", i), map[string]any{"conversation_id": "conv"}))
	}
	page.invoke("command", rawEnvelope(t, SchemaMessageCancel, "cancel", seam.MessageCancelRequest{TargetOperationID: "op-1"}))
	page.invoke("command", rawEnvelope(t, SchemaConversationStop, "stop", seam.ConversationStopRequest{ConversationID: "conv"}))
	page.invoke("command", rawEnvelope(t, SchemaLiveControlCommand, "live-stop", map[string]any{"operation_id": "op-1", "command_id": "cmd-1", "action": "stop"}))
	page.invoke("command", rawEnvelope(t, SchemaLiveControlCommand, "live-detach", map[string]any{"operation_id": "op-1", "command_id": "cmd-2", "action": "detach", "job_id": "job-1"}))
	page.invoke("command", rawEnvelope(t, seam.WorkerRosterSchema, "roster-stop", seam.WorkerRosterRequest{Action: seam.WorkerRosterActionStop, WorkOriginID: "wo-1", OperationID: "op-2"}))
	if gate.Depth() != 3 {
		t.Fatalf("a control request was queued: depth %d, want only the 3 reads", gate.Depth())
	}
	cancel := waitReply(t, page, "cancel")
	if cancel.Schema != SchemaMessageCancel || cancel.Payload["outcome"] != string(seam.CancelNotFound) || cancel.Payload["target_operation_id"] != "op-1" {
		t.Fatalf("cancel reply %#v", cancel)
	}
	if stop := waitReply(t, page, "stop"); stop.Schema != SchemaConversationStop || stop.Payload["outcome"] != string(seam.CancelNotFound) {
		t.Fatalf("stop reply %#v", stop)
	}
	for _, corr := range []string{"live-stop", "live-detach"} {
		reply := waitReply(t, page, corr)
		command, _ := reply.Payload["command"].(map[string]any)
		result, _ := command["result"].(map[string]any)
		if result["disposition"] != DispositionNothingRunningHostStarting || command["state"] != seam.LiveControlAlreadyDone || reply.Payload["error"] != nil {
			t.Fatalf("%s reply %#v", corr, reply)
		}
	}
	roster := waitReply(t, page, "roster-stop")
	if roster.Payload["disposition"] != DispositionNothingRunningHostStarting || roster.Payload["operation_id"] != "op-2" {
		t.Fatalf("roster reply %#v", roster)
	}
}

// Send, send now and a steer carry the person's text and start paid work. Held and
// fired after Publish they would send something the person may have given up on,
// so they are refused at once with the starting-up cause.
func TestStartupChatSendBeforePublishIsUnavailable(t *testing.T) {
	page := &startupPage{}
	gate := AttachStartup(page, StartupDeps{})
	defer gate.Close()
	page.invoke("command", rawEnvelope(t, SchemaMessageSend, "send", map[string]any{"text": "hi"}))
	page.invoke("command", rawEnvelope(t, SchemaInboxSubmit, "send-now", map[string]any{"mode": "interrupt", "text": "now"}))
	page.invoke("command", rawEnvelope(t, SchemaLiveControlCommand, "steer", map[string]any{"operation_id": "op-1", "command_id": "cmd-3", "action": "steer", "text": "left"}))
	if gate.Depth() != 0 {
		t.Fatalf("a chat send was queued: depth %d", gate.Depth())
	}
	for _, corr := range []string{"send", "send-now", "steer"} {
		reply := waitReply(t, page, corr)
		if reply.Schema != SchemaBridgeError || reply.Payload["code"] != string(seam.CodeRouteUnavailable) || reply.Payload["cause_type"] != string(seam.RefusalStartupIncomplete) {
			t.Fatalf("%s reply %#v", corr, reply)
		}
	}
}

func TestClassifyStartup(t *testing.T) {
	goal := func(action seam.GoalAction) json.RawMessage {
		return rawEnvelope(t, SchemaGoalsApply, "g", seam.GoalsRequest{ConversationID: "c", StandingAgentID: "a",
			Command: &seam.GoalCommand{Action: action, GoalID: "goal-1"}})
	}
	decode := func(raw json.RawMessage) Envelope {
		env, err := Decode("command", raw)
		if err != nil {
			t.Fatal(err)
		}
		return env
	}
	cases := []struct {
		name    string
		env     Envelope
		want    startupDecision
		control bool
	}{
		{"jobs cancel", decode(rawEnvelope(t, SchemaJobsCancel, "j", map[string]any{})), startupQueue, true},
		{"dag control", decode(rawEnvelope(t, seam.DAGControlSchema, "d", map[string]any{"action": "stop_run"})), startupQueue, true},
		{"goal pause", decode(goal(seam.GoalPause)), startupQueue, true},
		{"goal stop", decode(goal(seam.GoalStop)), startupQueue, true},
		{"goal resume", decode(goal(seam.GoalResume)), startupQueue, true},
		{"goal create", decode(goal(seam.GoalCreate)), startupQueue, false},
		{"roster read", decode(rawEnvelope(t, seam.WorkerRosterSchema, "r", seam.WorkerRosterRequest{Limit: 10})), startupQueue, false},
		{"catalog", decode(catalogEnvelope(t, "c", "")), startupQueue, false},
	}
	for _, tc := range cases {
		got := classifyStartup(tc.env)
		if got.decision != tc.want || got.control != tc.control {
			t.Errorf("%s: decision %v control %v, want %v %v", tc.name, got.decision, got.control, tc.want, tc.control)
		}
	}
}

// A slow request released by Publish delays neither another released request nor
// one that arrives after Publish.
func TestStartupReleasedRequestsDispatchConcurrently(t *testing.T) {
	page := &startupPage{}
	lanes := NewLanes(nil)
	defer func() { _ = lanes.Close(context.Background()) }()
	gate := AttachStartup(page, StartupDeps{Lanes: lanes})
	defer gate.Close()
	page.invoke("query", catalogEnvelope(t, "slow", "slow"))
	page.invoke("query", catalogEnvelope(t, "fast", ""))
	conversations := newGatedConversations()
	normal := startupNormalDeps(lanes, &fakeAuthority{})
	normal.Conversations = conversations
	if _, err := gate.Publish(normal); err != nil {
		t.Fatal(err)
	}
	select {
	case <-conversations.started:
	case <-time.After(2 * time.Second):
		t.Fatal("the slow request never started")
	}
	waitReply(t, page, "fast")
	page.invoke("query", catalogEnvelope(t, "later", ""))
	waitReply(t, page, "later")
	if _, done := replyFor(t, page, "slow"); done {
		t.Fatal("the slow request finished before it was released")
	}
	close(conversations.release)
	waitReply(t, page, "slow")
}

// A request waiting on a held owner does not hold up the normal owner, and is
// dispatched when that owner is released.
func TestStartupHeldOwnerDoesNotDelayOthers(t *testing.T) {
	page := &startupPage{}
	lanes := NewLanes(nil)
	defer func() { _ = lanes.Close(context.Background()) }()
	gate := AttachStartup(page, StartupDeps{Lanes: lanes})
	defer gate.Close()
	gate.HoldOwner(OwnerReview)
	page.invoke("query", rawEnvelope(t, seam.SchemaReviewQuery, "review", map[string]any{}))
	page.invoke("query", catalogEnvelope(t, "catalog", ""))
	if _, err := gate.Publish(startupNormalDeps(lanes, &fakeAuthority{})); err != nil {
		t.Fatal(err)
	}
	waitReply(t, page, "catalog")
	page.invoke("query", rawEnvelope(t, seam.SchemaReviewQuery, "review-late", map[string]any{}))
	if gate.Depth() != 2 {
		t.Fatalf("depth %d, want the 2 review requests waiting", gate.Depth())
	}
	if _, held := replyFor(t, page, "review"); held {
		t.Fatal("a review request ran while its owner was held")
	}
	gate.ReleaseOwner(OwnerReview)
	waitReply(t, page, "review")
	waitReply(t, page, "review-late")
	if gate.Depth() != 0 {
		t.Fatalf("depth %d after release", gate.Depth())
	}
}

// Publish keeps its own copy of Deps: the composition goes on changing its master
// copy, and the router reads the published one from many goroutines.
func TestPublishStoresCopyOfDeps(t *testing.T) {
	page := &startupPage{}
	lanes := NewLanes(nil)
	defer func() { _ = lanes.Close(context.Background()) }()
	gate := AttachStartup(page, StartupDeps{Lanes: lanes})
	defer gate.Close()
	first, second := &startupSource{}, &startupSource{}
	master := startupNormalDeps(lanes, &fakeAuthority{})
	master.StateSources = make([]StateSource, 1, 4)
	master.StateSources[0] = first
	if _, err := gate.Publish(master); err != nil {
		t.Fatal(err)
	}
	master.StateSources[0] = second
	master.StateSources = append(master.StateSources, second)
	gate.mu.RLock()
	kept := gate.normal.StateSources
	gate.mu.RUnlock()
	if len(kept) != 1 || kept[0] != StateSource(first) {
		t.Fatalf("the published copy followed the master: %v", kept)
	}
}

// chat.first_paint calls the hook once with the conversation and the event's
// non-secret fields, is acknowledged, and is harmless with no hook wired.
func TestChatFirstPaintCallsHookOnce(t *testing.T) {
	page := &startupPage{}
	lanes := NewLanes(nil)
	defer func() { _ = lanes.Close(context.Background()) }()
	gate := AttachStartup(page, StartupDeps{Lanes: lanes})
	defer gate.Close()
	type call struct {
		conversation seam.OpaqueID
		fields       map[string]any
	}
	calls := make(chan call, 4)
	normal := startupNormalDeps(lanes, &fakeAuthority{})
	normal.ChatFirstPaint = func(id seam.OpaqueID, fields map[string]any) { calls <- call{id, fields} }
	if _, err := gate.Publish(normal); err != nil {
		t.Fatal(err)
	}
	event := seam.UIEvent{Level: seam.UIEventInfo, Event: "chat.first_paint", Surface: seam.UISurfaceChat, ConversationID: "conv-9",
		Fields: map[string]seam.UIEventValue{"messages": float64(40), "api_token": "secret"}}
	page.invoke("command", rawEnvelope(t, seam.SchemaUIEvent, "paint", event))
	reply := waitReply(t, page, "paint")
	if reply.Schema != seam.SchemaUIEvent {
		t.Fatalf("reply %#v", reply)
	}
	got := <-calls
	if got.conversation != "conv-9" || got.fields["messages"] != float64(40) {
		t.Fatalf("hook saw %#v", got)
	}
	if _, leaked := got.fields["api_token"]; leaked {
		t.Fatal("a credential-named field reached the hook")
	}
	select {
	case extra := <-calls:
		t.Fatalf("hook called twice: %#v", extra)
	case <-time.After(50 * time.Millisecond):
	}

	bare := &startupPage{}
	bareGate := AttachStartup(bare, StartupDeps{Lanes: lanes})
	defer bareGate.Close()
	if _, err := bareGate.Publish(startupNormalDeps(lanes, &fakeAuthority{})); err != nil {
		t.Fatal(err)
	}
	bare.invoke("command", rawEnvelope(t, seam.SchemaUIEvent, "paint-bare", event))
	waitReply(t, bare, "paint-bare")
}
