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
	"testing/synctest"
	"time"

	"github.com/gorilla/websocket"
	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/hostwire"
	"github.com/jeffpierce/gormlin/internal/message"
)

func TestRemoteViewPublishReleasesIndependentViewers(t *testing.T) {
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
	v, serverURL := newRemoteViewTestServer(t, &windowStartup{log: log, store: store, surface: desktop})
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
	waitForRemoteWaiters(t, v, 2)
	ready := hostReady{Schema: hostwire.SchemaHostReady, HostIncarnation: "test-host", ChatOnly: true}
	if err := v.Publish(deps, ready); err == nil {
		t.Fatal("Publish accepted chat-only readiness")
	}
	select {
	case got := <-dials:
		if got.conn != nil {
			_ = got.conn.Close()
		}
		t.Fatalf("upgrade completed before full publication: %v", got.err)
	default:
	}
	ready.ChatOnly = false
	incomplete := deps
	incomplete.Authority = nil
	if err := v.Publish(incomplete, ready); err == nil {
		t.Fatal("Publish accepted incomplete viewer dependencies")
	}
	if err := v.Publish(deps, ready); err != nil {
		t.Fatal(err)
	}
	nextReady := func() hostReady {
		got := <-dials
		if got.err != nil {
			t.Fatal(got.err)
		}
		return readRemoteReady(t, got.conn)
	}
	first, second := nextReady(), nextReady()
	for _, got := range []hostReady{first, second} {
		if got.HostIncarnation != ready.HostIncarnation || got.ChatOnly ||
			got.Standing.ConversationID != string(desktop.Conversation.ConversationID) ||
			got.Endpoint == nil || got.Attachment == nil || got.Endpoint.EndpointID == desktop.Endpoint.EndpointID ||
			got.Attachment.EndpointID != got.Endpoint.EndpointID {
			t.Fatalf("invalid viewer ready payload: %+v", got)
		}
	}
	if first.Endpoint.EndpointID == second.Endpoint.EndpointID || first.Attachment.AttachmentID == second.Attachment.AttachmentID {
		t.Fatal("viewers share endpoint or attachment ownership")
	}
	if err := v.Publish(deps, ready); err == nil {
		t.Fatal("Publish replaced the full graph")
	}
}

func readRemoteReady(t *testing.T, conn *websocket.Conn) hostReady {
	t.Helper()
	defer conn.Close()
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
	if err := conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""),
		time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	return frame.Payload.Ready
}

func TestRemoteViewPendingAdmissionAndCancellation(t *testing.T) {
	v, url := newRemoteViewTestServer(t, &windowStartup{log: slog.Default()})
	client := &http.Client{Timeout: 5 * time.Second}
	t.Cleanup(client.CloseIdleConnections)
	status := make(chan int, remoteViewerWaitLimit)
	start := func(ctx context.Context) {
		go func() { status <- remoteUpgradeStatus(client, ctx, url, url) }()
	}
	if got := remoteUpgradeStatus(client, context.Background(), url, "http://different-origin"); got != http.StatusForbidden {
		t.Fatalf("wrong origin status = %d, want 403", got)
	}
	peer, cancelPeer := context.WithCancel(context.Background())
	defer cancelPeer()
	start(peer)
	for range remoteViewerWaitLimit - 1 {
		start(context.Background())
	}
	waitForRemoteWaiters(t, v, remoteViewerWaitLimit)
	if got := remoteUpgradeStatus(client, context.Background(), url, url); got != http.StatusServiceUnavailable {
		t.Fatalf("excess viewer status = %d, want 503", got)
	}
	cancelPeer()
	waitForRemoteWaiters(t, v, remoteViewerWaitLimit-1)
	if got := <-status; got != 0 {
		t.Fatalf("cancelled peer received unexpected status %d", got)
	}
	start(context.Background())
	waitForRemoteWaiters(t, v, remoteViewerWaitLimit)
	if err := v.Close(); err != nil {
		t.Fatal(err)
	}
	for range remoteViewerWaitLimit {
		if got := <-status; got != http.StatusServiceUnavailable {
			t.Fatalf("host-close viewer status = %d, want 503", got)
		}
	}
	if err := v.Publish(bridge.Deps{StateFanout: bridge.NewStateFanout(nil)},
		hostReady{Schema: hostwire.SchemaHostReady, HostIncarnation: "test-host"}); !errors.Is(err, errRemoteViewClosed) {
		t.Fatalf("Publish after Close: %v", err)
	}
}

func TestRemoteViewPendingWaitExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := newRemoteView(&windowStartup{log: slog.Default()}, "")
		defer v.cancel()
		started := time.Now()
		if _, err := v.awaitViewer(t.Context()); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("wait expiry: %v", err)
		}
		if elapsed := time.Since(started); elapsed != remoteViewerWaitTimeout || v.waiting != 0 {
			t.Fatalf("expired after %s with %d pending viewers", elapsed, v.waiting)
		}
	})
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

func waitForRemoteWaiters(t *testing.T, v *remoteView, want int) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		v.mu.Lock()
		got := v.waiting
		v.mu.Unlock()
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("pending viewers = %d, want %d", got, want)
		}
	}
}
