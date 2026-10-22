package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/diaghost"
	"github.com/jeffpierce/gormlin/internal/seam"
	"testing"
)

// Regression for losing a valid startup backlog at the bounded-lane join.
// It checks wire delivery and independent early owners, not app acceptance.
func TestStartupSessionQueuesBacklogAndKeepsEarlyOwnersLive(t *testing.T) {
	page := &startupPage{}
	lanes := NewLanes(DefaultLaneConfig(), nil)
	defer func() { _ = lanes.Close(context.Background()) }()
	host := diaghost.New(diag.NewRing(), "session", "")
	windowCalls := 0
	gate := AttachStartup(page, StartupDeps{Lanes: lanes, HostDiagnostics: host,
		WindowControl: func(string) (string, error) { windowCalls++; return "maximized", nil }})
	for i := 0; i < 128; i++ {
		page.invoke("query", rawEnvelope(t, SchemaTranscriptLoad, fmt.Sprintf("queued-%03d", i), map[string]any{"conversation_id": "conv"}))
	}
	if gate.Depth() != 128 || len(page.snapshot()) != 0 {
		t.Fatal("valid requests were not retained before readiness")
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
		var env struct {
			CorrelationID string `json:"correlation_id"`
		}
		raw, err := json.Marshal(post.payload)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatal(err)
		}
		if post.kind != "reply" {
			t.Fatalf("startup request ended as %s for %s", post.kind, env.CorrelationID)
		}
		if delivered[env.CorrelationID] {
			t.Fatalf("duplicate reply for %s", env.CorrelationID)
		}
		delivered[env.CorrelationID] = true
	}
	for i := 0; i < 128; i++ {
		if !delivered[fmt.Sprintf("queued-%03d", i)] {
			t.Fatal("queued request lost")
		}
	}
	if page.registrations != 1 {
		t.Fatal("page handler was registered more than once")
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
