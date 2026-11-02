package bridge

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/diaghost"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRouter_UnknownSchema(t *testing.T) {
	ch := &fakePageChannel{}
	deps := Deps{
		Authority: &fakeAuthority{},
		Store:     &fakeStore{},
		Lanes:     NewLanes(nil),
	}
	Attach(ch, deps)

	ch.invoke("query", rawEnvelope(t, "gormlin.unknown.thing.v1", "corr-1", map[string]any{}))

	posts := ch.snapshot()
	if len(posts) != 1 {
		t.Fatalf("want 1 post, got %d", len(posts))
	}
	if posts[0].kind != "reply" {
		t.Fatalf("want reply kind, got %q", posts[0].kind)
	}
	errPayload, ok := posts[0].payload.(errorPayload)
	if !ok {
		t.Fatalf("want errorPayload, got %T", posts[0].payload)
	}
	if errPayload.SchemaVersion != SchemaBridgeError {
		t.Fatalf("want schema %q, got %q", SchemaBridgeError, errPayload.SchemaVersion)
	}
	if errPayload.Error.Code != CodeBridgeUnknownSchema {
		t.Fatalf("want code %q, got %q", CodeBridgeUnknownSchema, errPayload.Error.Code)
	}
}

func TestRouter_Send_OrderedThroughSink(t *testing.T) {
	ch := &fakePageChannel{}
	done := make(chan struct{})
	auth := &fakeAuthority{
		sendFunc: func(ctx context.Context, cmd seam.SendCommand, sink message.Sink) (seam.Accepted, error) {
			defer close(done)
			if err := sink.Accepted(seam.Accepted{CommandID: cmd.CommandID}); err != nil {
				t.Errorf("sink.Accepted: %v", err)
			}
			if err := sink.Emit(seam.StreamEvent{Sequence: 0}); err != nil {
				t.Errorf("sink.Emit: %v", err)
			}
			if err := sink.Result(seam.Result{MessageID: cmd.MessageID}); err != nil {
				t.Errorf("sink.Result: %v", err)
			}
			return seam.Accepted{CommandID: cmd.CommandID}, nil
		},
	}
	deps := Deps{
		Authority: auth,
		Store:     &fakeStore{},
		Lanes:     NewLanes(nil),
	}
	Attach(ch, deps)

	ch.invoke("command", rawEnvelope(t, SchemaMessageSend, "corr-send", map[string]any{
		"command_id":       "cmd-1",
		"model_binding_id": "bind-1",
	}))
	waitFor(t, done)

	posts := ch.snapshot()
	if len(posts) != 3 {
		t.Fatalf("want 3 posts (accepted, stream, result), got %d", len(posts))
	}
	if _, ok := posts[0].payload.(outboundPayload); !ok {
		t.Fatalf("post 0: want outboundPayload, got %T", posts[0].payload)
	}
	first := posts[0].payload.(outboundPayload)
	if first.SchemaVersion != seam.SchemaAccepted {
		t.Fatalf("post 0: want accepted schema, got %q", first.SchemaVersion)
	}
	second := posts[1].payload.(outboundPayload)
	if second.SchemaVersion != seam.SchemaStreamEvent {
		t.Fatalf("post 1: want stream schema, got %q", second.SchemaVersion)
	}
	third := posts[2].payload.(outboundPayload)
	if third.SchemaVersion != seam.SchemaResult {
		t.Fatalf("post 2: want result schema, got %q", third.SchemaVersion)
	}
}

func TestRouter_Cancel(t *testing.T) {
	ch := &fakePageChannel{}
	auth := &fakeAuthority{
		cancelFunc: func(ctx context.Context, target seam.OpaqueID) (seam.CancelOutcome, error) {
			return seam.CancelledBeforeStart, nil
		},
	}
	deps := Deps{
		Authority: auth,
		Store:     &fakeStore{},
		Lanes:     NewLanes(nil),
	}
	Attach(ch, deps)

	ch.invoke("command", rawEnvelope(t, SchemaMessageCancel, "corr-cancel", map[string]any{
		"target_operation_id": "op-1",
	}))
	waitForPosts(t, ch, 1)

	posts := ch.snapshot()
	if len(posts) != 1 {
		t.Fatalf("want 1 post, got %d", len(posts))
	}
	out, ok := posts[0].payload.(outboundPayload)
	if !ok {
		t.Fatalf("want outboundPayload, got %T", posts[0].payload)
	}
	if out.SchemaVersion != SchemaMessageCancel {
		t.Fatalf("want schema %q, got %q", SchemaMessageCancel, out.SchemaVersion)
	}
	body, ok := out.Inner.(map[string]any)
	if !ok {
		t.Fatalf("want map inner, got %T", out.Inner)
	}
	if body["outcome"] != seam.CancelledBeforeStart {
		t.Fatalf("want outcome %q, got %v", seam.CancelledBeforeStart, body["outcome"])
	}
}

func TestRouter_HostDiagnostics_UsesRegisteredMetrics(t *testing.T) {
	ch := &fakePageChannel{}
	lanes := NewLanes(nil)
	host := diaghost.New(diag.NewRing(), "test-session", "test.log")
	if err := host.RegisterMetrics(func(context.Context) (seam.HostMetricsDiagnostics, error) {
		return seam.HostMetricsDiagnostics{BridgeQueues: lanes.Depths()}, nil
	}); err != nil {
		t.Fatal(err)
	}
	deps := Deps{Authority: &fakeAuthority{}, HostDiagnostics: host, Store: &fakeStore{}, Lanes: lanes}
	Attach(ch, deps)

	ch.invoke("query", rawEnvelope(t, SchemaHostDiagnostics, "corr-host-diag", map[string]any{}))
	waitForPosts(t, ch, 1)

	posts := ch.snapshot()
	if len(posts) != 1 {
		t.Fatalf("want 1 post, got %d", len(posts))
	}
	out := posts[0].payload.(outboundPayload)
	if out.SchemaVersion != SchemaHostDiagnostics {
		t.Fatalf("want schema %q, got %q", SchemaHostDiagnostics, out.SchemaVersion)
	}
	snap, ok := out.Inner.(seam.HostDiagnosticsReply)
	if !ok {
		t.Fatalf("want HostDiagnosticsReply, got %T", out.Inner)
	}
	if snap.SessionID != "test-session" || snap.Recent.LogPath != "test.log" {
		t.Fatalf("host identity missing from diagnostics reply: %+v", snap)
	}
	if snap.Metrics == nil {
		t.Fatalf("registered metrics section missing: %+v", snap)
	}
}

func TestRouter_TranscriptLoad_NullResolvesStandingMain(t *testing.T) {
	ch := &fakePageChannel{}
	standing := seam.Conversation{ConversationID: "conv-main", HeadID: "head-1", Generation: 1, StandingAgentID: seam.StandingAgentID}
	store := &fakeStore{
		standing: standing,
		transcripts: map[seam.OpaqueID]seam.Transcript{
			"conv-main": {Conversation: standing, Entries: nil},
		},
	}
	deps := Deps{
		Authority: &fakeAuthority{},
		Store:     store,
		Lanes:     NewLanes(nil),
	}
	Attach(ch, deps)

	ch.invoke("query", rawEnvelope(t, SchemaTranscriptLoad, "corr-transcript", map[string]any{
		"conversation_id": nil,
	}))

	// transcript.load runs on the diagnostic lane synchronously enough for a
	// bounded retry loop; give the goroutine a moment to land.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(ch.snapshot()) > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	if !store.ensureCalled {
		t.Fatal("want EnsureStandingMain called for null conversation_id")
	}
	posts := ch.snapshot()
	if len(posts) != 1 {
		t.Fatalf("want 1 post, got %d", len(posts))
	}
	out := posts[0].payload.(outboundPayload)
	if out.SchemaVersion != SchemaTranscriptLoad {
		t.Fatalf("want schema %q, got %q", SchemaTranscriptLoad, out.SchemaVersion)
	}
	body := out.Inner.(map[string]any)
	if body["conversation_id"] != standing.ConversationID {
		t.Fatalf("want conversation_id %q, got %v", standing.ConversationID, body["conversation_id"])
	}
}

func TestRouter_CommandBacklogKeepsCancelAndDiagnosticsLive(t *testing.T) {
	ch := &fakePageChannel{}
	block := make(chan struct{})
	started := make(chan struct{}, 1)
	var startOnce sync.Once
	auth := &fakeAuthority{
		sendFunc: func(ctx context.Context, cmd seam.SendCommand, sink message.Sink) (seam.Accepted, error) {
			startOnce.Do(func() { started <- struct{}{} })
			<-block // hold the command drainer while more work is admitted
			return seam.Accepted{}, nil
		},
		cancelFunc: func(context.Context, seam.OpaqueID) (seam.CancelOutcome, error) {
			return seam.CancelledBeforeStart, nil
		},
		diagFunc: func(ctx context.Context) (seam.DiagnosticSnapshot, error) {
			return seam.DiagnosticSnapshot{QueueDepths: map[seam.AdmissionLane]seam.QueueDepth{}}, nil
		},
	}
	lanes := NewLanes(nil)
	host := diaghost.New(diag.NewRing(), "test-session", "test.log")
	deps := Deps{Authority: auth, HostDiagnostics: host, Store: &fakeStore{}, Lanes: lanes}
	Attach(ch, deps)
	defer lanes.Close(context.Background())
	defer close(block)

	ch.invoke("command", rawEnvelope(t, SchemaMessageSend, "corr-blocker", map[string]any{
		"command_id": "cmd-blocker", "model_binding_id": "bind-1",
	}))
	waitFor(t, started)
	const backlog = 20
	for i := 0; i < backlog; i++ {
		ch.invoke("command", rawEnvelope(t, SchemaMessageSend, fmt.Sprintf("corr-%d", i), map[string]any{
			"command_id": fmt.Sprintf("cmd-%d", i), "model_binding_id": "bind-1",
		}))
	}
	if depth := lanes.Depths()[seam.LaneCommand]; depth.Depth != backlog || depth.Bound != 0 {
		t.Fatalf("command backlog did not retain actual unbounded depth: %+v", depth)
	}

	// Diagnostic lane must still answer while the command lane is wedged
	// and Cancel must still reach its own handler.
	ch.invoke("query", rawEnvelope(t, SchemaHostDiagnostics, "corr-host-diag-while-wedged", map[string]any{}))
	ch.invoke("command", rawEnvelope(t, SchemaMessageCancel, "corr-cancel-while-wedged", map[string]any{"target_operation_id": "op-1"}))
	waitForPosts(t, ch, 2)
	posts := ch.snapshot()
	var sawDiagnostics, sawCancel bool
	for _, post := range posts {
		if out, ok := post.payload.(outboundPayload); ok {
			sawDiagnostics = sawDiagnostics || out.SchemaVersion == SchemaHostDiagnostics
			sawCancel = sawCancel || out.SchemaVersion == SchemaMessageCancel
		}
	}
	if !sawDiagnostics || !sawCancel {
		t.Fatalf("cancel and diagnostics did not both answer during command backlog: %+v", posts)
	}
}
