package mcpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// newAskingEventRig is a server whose "profile" tool asks the person through
// an input round (protocol 2026-07-28), with a JSON log for the call's event.
// When dropCancel is set, the second tools/call, the round that carries the
// person's cancel, is cut off by closing its connection: the cancel is not
// delivered.
func newAskingEventRig(t *testing.T, dropCancel bool) (*eventRig, *askuser.Service) {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "asking-fixture", Version: "test"},
		&mcp.ServerOptions{SupportedProtocolVersions: []string{modernProtocol}})
	askingTools(nil, nil)(server)
	inner := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true})
	var calls atomic.Int32
	rig := &eventRig{t: t, log: &lockedLog{}, release: make(chan struct{})}
	rig.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		var m struct {
			Method string `json:"method"`
		}
		_ = json.Unmarshal(body, &m)
		if m.Method == "tools/call" && calls.Add(1) == 2 && dropCancel {
			conn, _, _ := w.(http.Hijacker).Hijack()
			_ = conn.Close()
			return
		}
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(rig.server.Close)
	rig.manager = NewManager(context.Background(), slog.New(slog.NewJSONHandler(rig.log, &slog.HandlerOptions{Level: slog.LevelDebug})), nil)
	t.Cleanup(func() { _ = rig.manager.Close() })
	questions := askuser.New()
	rig.manager.SetQuestions(questions)
	cfg := seam.MCPServerConfig{Name: "fixture", Enabled: true, Transport: "streamable-http", URL: rig.server.URL}
	if err := rig.manager.ApplyConfig(context.Background(), []seam.MCPServerConfig{cfg}, 1); err != nil {
		t.Fatalf("connect: %v", err)
	}
	return rig, questions
}

// Sol's review of 2539e27: a stopped call whose last captured reply was the
// server's input_required question was recorded as effect committed, so its
// event wrote at INFO and below the WARN floor. A question is not a result,
// and the cancel round's answer is discarded: the effect is unknown, and the
// event writes at WARN, whether or not the cancel was delivered.
func TestStoppedInputRoundKeepsEffectUnknown(t *testing.T) {
	for _, tc := range []struct {
		name       string
		dropCancel bool
		cancel     string
	}{{"cancel delivered", false, "delivered"}, {"cancel not delivered", true, "not_delivered"}} {
		t.Run(tc.name, func(t *testing.T) {
			rig, questions := newAskingEventRig(t, tc.dropCancel)
			ctx, stop := context.WithCancel(callContext(context.Background(), "conversation-1", "operation-1", "tool-call-1", ""))
			done := make(chan error, 1)
			go func() { _, err := rig.manager.Call(ctx, "fixture", "profile", nil); done <- err }()
			deadline := time.Now().Add(10 * time.Second)
			for len(questions.Pending()) == 0 && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}
			if len(questions.Pending()) == 0 {
				t.Fatal("the server's question never reached the card")
			}
			stop()
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("a stopped call succeeded")
				}
			case <-time.After(15 * time.Second):
				t.Fatal("the stopped call did not end")
			}
			event := rig.onlyEvent()
			if event["effect_state"] != "unknown" || event["level"] != "WARN" || event["outcome"] != "cancelled" {
				t.Fatalf("event = %v", event)
			}
			if got := group(event, "fields")["cancel_round"]; got != tc.cancel {
				t.Fatalf("cancel_round = %v, want %s: %v", got, tc.cancel, event)
			}
		})
	}
}
