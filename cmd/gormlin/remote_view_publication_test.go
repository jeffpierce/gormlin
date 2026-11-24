package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/hostwire"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRemoteViewPromotesIndependentViewersOnTheirExistingSockets(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	root := t.TempDir()
	h, err := homes.Open(root, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.Close(); err != nil {
			t.Error(err)
		}
	})
	store := conversation.NewStore(h, log)
	if err := store.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	desktop, err := openConversationSurface(ctx, store, "manual")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeConversationSurface(store, desktop.Endpoint) })
	authority := message.New(message.Config{Store: store, Journal: store, Logger: log})
	t.Cleanup(authority.Close)
	lanes := bridge.NewLanes(log)
	t.Cleanup(func() {
		if err := lanes.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	deps := bridge.Deps{
		Log: log, Lanes: lanes, Authority: authority, Config: config.NewAuthority(config.Config{}, log),
		Store: store, Conversations: store, Journal: store, StateFanout: bridge.NewStateFanout(log),
	}
	t.Cleanup(deps.StateFanout.Close)
	window := &windowStartup{log: log, store: store, surface: desktop, lanes: lanes}
	window.prepareChatReadiness()
	v, serverURL := newRemoteViewTestServer(t, window)
	client := &http.Client{Timeout: 5 * time.Second}
	t.Cleanup(client.CloseIdleConnections)
	if status := remoteUpgradeStatus(client, ctx, serverURL, "http://different-origin"); status != http.StatusForbidden {
		t.Fatalf("wrong origin status = %d, want 403", status)
	}
	type dialResult struct {
		conn *websocket.Conn
		err  error
	}
	dials := make(chan dialResult, 2)
	for range 2 {
		go func() {
			dialer := websocket.Dialer{}
			conn, resp, err := dialer.DialContext(ctx, "ws"+strings.TrimPrefix(serverURL, "http")+"/lan/ws",
				http.Header{"Origin": {serverURL}})
			if resp != nil && err != nil {
				_ = resp.Body.Close()
			}
			dials <- dialResult{conn, err}
		}()
	}
	firstConnection, secondConnection := <-dials, <-dials
	for _, dial := range []dialResult{firstConnection, secondConnection} {
		if dial.err != nil {
			t.Fatal(dial.err)
		}
		t.Cleanup(func() { _ = dial.conn.Close() })
	}
	first := readRemoteReady(t, firstConnection.conn)
	second := readRemoteReady(t, secondConnection.conn)
	ready := *window.chatReady
	for _, got := range []hostReady{first, second} {
		if got.HostIncarnation != ready.HostIncarnation || !got.ChatOnly ||
			got.Standing.ConversationID != string(desktop.Conversation.ConversationID) ||
			got.Endpoint == nil || got.Attachment == nil || got.Endpoint.EndpointID == desktop.Endpoint.EndpointID ||
			got.Attachment.EndpointID != got.Endpoint.EndpointID {
			t.Fatalf("invalid viewer saved chat readiness: %+v", got)
		}
	}
	if first.Endpoint.EndpointID == second.Endpoint.EndpointID || first.Attachment.AttachmentID == second.Attachment.AttachmentID {
		t.Fatal("viewers share endpoint or attachment ownership")
	}
	checkRemoteSavedChat(t, firstConnection.conn, first)
	checkRemoteSavedChat(t, secondConnection.conn, second)
	if err := v.Publish(deps, ready); err == nil {
		t.Fatal("Publish accepted chat-only readiness")
	}
	ready.ChatOnly = false
	incomplete := deps
	incomplete.Authority = nil
	if err := v.Publish(incomplete, ready); err == nil {
		t.Fatal("Publish accepted incomplete viewer dependencies")
	}
	otherHost := ready
	otherHost.HostIncarnation = "another-host"
	if err := v.Publish(deps, otherHost); err == nil {
		t.Fatal("Publish accepted readiness from a different host")
	}
	if err := v.Publish(deps, ready); err != nil {
		t.Fatal(err)
	}
	for _, pair := range []struct {
		conn  *websocket.Conn
		early hostReady
	}{{firstConnection.conn, first}, {secondConnection.conn, second}} {
		full := readRemoteReady(t, pair.conn)
		if full.ChatOnly || full.HostIncarnation != ready.HostIncarnation ||
			full.Endpoint == nil || *full.Endpoint != *pair.early.Endpoint ||
			full.Attachment == nil || full.Attachment.AttachmentID != pair.early.Attachment.AttachmentID {
			t.Fatalf("full readiness replaced the viewer's saved chat identity: %+v", full)
		}
	}
	if err := v.Publish(deps, ready); err == nil {
		t.Fatal("Publish replaced the full graph")
	}
	if err := v.Close(); err != nil {
		t.Fatal(err)
	}
	if err := v.Publish(deps, ready); !errors.Is(err, errRemoteViewClosed) {
		t.Fatalf("Publish after Close: %v", err)
	}
}

func checkRemoteSavedChat(t *testing.T, conn *websocket.Conn, ready hostReady) {
	t.Helper()
	a := ready.Attachment
	coordinate := seam.AttachmentCoordinate{ConversationID: a.ConversationID, AttachmentID: a.AttachmentID,
		AttachmentRevision: a.Revision}
	query := seam.ConversationHydrateRequest{AttachmentCoordinate: coordinate, PagedHistory: true}
	kind, payload := bridge.OutboundWire(bridge.KindQuery, seam.SchemaConversationHydrate, "early-hydrate", query)
	if err := conn.WriteJSON(map[string]any{"kind": kind, "payload": payload}); err != nil {
		t.Fatal(err)
	}
	var frame struct {
		Kind    string `json:"kind"`
		Payload struct {
			Schema        string                          `json:"schema_version"`
			CorrelationID string                          `json:"correlation_id"`
			Reply         seam.ConversationHydrationReply `json:"payload"`
		}
	}
	if err := conn.ReadJSON(&frame); err != nil {
		t.Fatal(err)
	}
	got := frame.Payload.Reply
	if frame.Kind != string(bridge.KindReply) || frame.Payload.Schema != seam.SchemaConversationHydrate ||
		frame.Payload.CorrelationID != "early-hydrate" || got.Attachment.AttachmentID != a.AttachmentID ||
		got.Transcript.ConversationID != a.ConversationID || got.ModelChoice != nil {
		t.Fatalf("saved-chat hydrate returned %+v", frame)
	}
}

func readRemoteReady(t *testing.T, conn *websocket.Conn) hostReady {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(4 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var frame struct {
		Kind    string
		Payload struct {
			Schema string    `json:"schema_version"`
			Ready  hostReady `json:"payload"`
		}
	}
	if err := conn.ReadJSON(&frame); err != nil {
		t.Fatal(err)
	}
	if frame.Kind != string(bridge.KindEvent) || frame.Payload.Schema != hostwire.SchemaHostReady {
		t.Fatalf("unexpected first viewer frame: %+v", frame)
	}
	return frame.Payload.Ready
}

func remoteUpgradeStatus(client *http.Client, ctx context.Context, url, origin string) int {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url+"/lan/ws", nil)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	req.Header.Set("Origin", origin)
	resp, err := client.Do(req)
	if err != nil {
		return 0
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func newRemoteViewTestServer(t *testing.T, w *windowStartup) (*remoteView, string) {
	t.Helper()
	v := newRemoteView(w, "")
	mux := http.NewServeMux()
	mux.HandleFunc("/lan/ws", v.socket)
	server := httptest.NewUnstartedServer(mux)
	v.server = server.Config
	close(v.done) // httptest owns Serve; Close still owns the handler lifetime.
	server.Start()
	t.Cleanup(func() {
		if err := v.Close(); err != nil {
			t.Error(err)
		}
		server.Close()
	})
	return v, server.URL
}
