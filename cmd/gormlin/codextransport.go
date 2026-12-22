package main

// codextransport.go — the bridge between the codex adapter's
// Transport seam (internal/provider/codex, Dial / raw Do / Notifications
// channel) and the landed appserver transport (appserver.Dial / Conn.Do /
// callback notifications). Split from providers.go for the 300-line house
// limit. It owns the protocol impedance matches the join proved necessary:
//   - turn/start reshaping: the wire returns {turn:{id}} while the adapter
//     decodes {turnId}; thread/read/start/resume retain the full wire result
//     so the continuation classifier can reconcile the actual thread tip;
//   - turn/start params: the adapter sends input as a plain string, the wire
//     wants []UserInput and an optional model pointer;
//   - notification vocabulary: the real token-usage notification is
//     thread/tokenUsage/updated (appserver/wire.go NotifTokenUsage); the
//     adapter listens for turn/tokenUsage (events.go).

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/assets"
	provcodex "github.com/jeffpierce/gormlin/internal/provider/codex"
	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/providerhost"
)

// codexTransport implements provcodex.Transport over one appserver.Conn per
// dial. Ownership: mu guards conn and notif. Dial/Do/Close run on the message
// authority's single dispatch worker; the notification callbacks run on the
// transport's read loop and only ever use the channel captured at Dial time,
// so a later re-dial cannot race them onto a stale channel.
type codexTransport struct {
	log   *slog.Logger
	mu    sync.Mutex
	conn  *appserver.Conn
	notif chan provcodex.InboundMessage
}

func newCodexTransport(log *slog.Logger) *codexTransport {
	return &codexTransport{log: log, notif: make(chan provcodex.InboundMessage)}
}

// Dial locates the codex binary, starts `codex app-server`, and completes
// the initialize/initialized handshake (appserver.Dial owns it). Resolution
// happens at every dial — not once at construction — which is what makes the
// sibling-liveness witness honest: renaming the binary between launches
// changes this call's outcome.
func (t *codexTransport) Dial(ctx context.Context, env []string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.conn != nil {
		return nil
	}
	bin, err := resolveCodexBinary(env)
	if err != nil {
		return fmt.Errorf("codex transport: %w", err)
	}

	notif := make(chan provcodex.InboundMessage, 256)
	conn, err := appserver.Dial(ctx, appserver.Options{
		Binary:        bin,
		Env:           env,
		ClientName:    "gormlin",
		ClientVersion: assets.BuildVersion,
		Capabilities:  &appserver.Capabilities{ExperimentalAPI: true},
		OnToolCall: func(params json.RawMessage, reply func(any, error)) bool {
			if len(params) > 512*1024 {
				return false
			}
			message := provcodex.InboundMessage{Method: appserver.ReqToolCall, Params: append(json.RawMessage(nil), params...), Request: true, Reply: reply}
			select {
			case notif <- message:
				return true
			default:
				return false
			}
		},
		OnNotification: func(method string, params json.RawMessage) {
			m, p, ok := t.translateNotification(method, params)
			if !ok {
				return
			}
			notif <- provcodex.InboundMessage{Method: m, Params: p}
		},
		OnServerRequest: func(method string, params json.RawMessage) (any, error) {
			// Surface the request to the adapter (which fails the turn with
			// typed evidence rather than guessing an answer) and answer the
			// server with an error so it is never left waiting.
			notif <- provcodex.InboundMessage{Method: method, Params: params, ID: json.RawMessage(`"unanswered"`)}
			return nil, fmt.Errorf("gormlin does not auto-answer %s", method)
		},
	})
	if err != nil {
		return provcodex.BoundedRPCError(err)
	}
	t.log.Info("codex transport: dialed", "module", "provider.codex", "binary", bin,
		"user_agent", conn.Init.UserAgent, "codex_home", conn.Init.CodexHome)

	// Child death mid-turn: the read loop has exited when Done fires, so a
	// server-request-shaped synthetic message ends the adapter's wait with a
	// typed failure instead of a hang. Non-blocking: after a completed turn
	// nobody drains the channel and the marker is simply dropped.
	go func(c *appserver.Conn, ch chan provcodex.InboundMessage) {
		<-c.Done()
		select {
		case ch <- provcodex.InboundMessage{Method: "transport/closed", ID: json.RawMessage(`"transport-closed"`)}:
		default:
		}
	}(conn, notif)

	t.conn, t.notif = conn, notif
	return nil
}

// ServerUserAgent identifies the exact app-server answering this transport.
func (t *codexTransport) ServerUserAgent() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.conn == nil {
		return ""
	}
	return t.conn.Init.UserAgent
}

// Do translates the adapter's raw request onto the typed appserver calls,
// reshaping results to the shapes the adapter decodes (see the file comment).
func (t *codexTransport) Do(ctx context.Context, method string, params any) (json.RawMessage, error) {
	t.mu.Lock()
	conn := t.conn
	t.mu.Unlock()
	if conn == nil {
		return nil, fmt.Errorf("codex transport: not dialed")
	}
	t.log.Debug("codex transport: do", "module", "provider.codex", "method", method)

	switch method {
	case appserver.MethodInitialize:
		// The handshake already ran inside Dial; a second wire initialize
		// would be a protocol violation. Echo the cached result.
		return json.Marshal(conn.Init)

	case appserver.MethodTurnStart:
		wire, err := provcodex.NormalizeTurnStartParams(params)
		if err != nil {
			return nil, err
		}
		var raw json.RawMessage
		if err := conn.Do(ctx, appserver.MethodTurnStart, wire, &raw); err != nil {
			return nil, provcodex.BoundedRPCError(err)
		}
		return provcodex.NormalizeTurnStartResult(raw)
	case appserver.MethodTurnInterrupt:
		var in appserver.TurnInterruptParams
		if err := remarshal(params, &in); err != nil {
			return nil, fmt.Errorf("codex transport: turn/interrupt params: %w", err)
		}
		var raw json.RawMessage
		err := conn.Do(ctx, appserver.MethodTurnInterrupt, in, &raw)
		t.log.Info("codex transport: turn/interrupt", "module", "provider.codex",
			"thread_id", in.ThreadID, "turn_id", in.TurnID, "reply_bytes", len(raw),
			"err", provcodex.BoundedRPCError(err))
		return raw, provcodex.BoundedRPCError(err)

	default:
		var raw json.RawMessage
		err := conn.Do(ctx, method, params, &raw)
		return raw, provcodex.BoundedRPCError(err)
	}
}

// Notifications returns the channel for the current dial.
func (t *codexTransport) Notifications() <-chan provcodex.InboundMessage {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.notif
}

// Close releases the child; the next Dial starts a fresh one.
func (t *codexTransport) Close() error {
	t.mu.Lock()
	conn := t.conn
	t.conn = nil
	t.mu.Unlock()
	if conn == nil {
		return nil
	}
	return conn.Close()
}

// Account-specific environment remains a launch input; installation discovery
// is owned by the same resolver as enrollment, route launch and recovery.
func resolveCodexBinary(_ []string) (string, error) {
	if path, ok := providerhost.FindCodexExecutable(slog.Default(), "legacy-codex-launch"); ok {
		return path, nil
	}
	return "", fmt.Errorf("Codex installation is unavailable")
}

// translateNotification maps real wire notifications onto the adapter's
// expected vocabulary. Everything except token usage passes through by name.
func (t *codexTransport) translateNotification(method string, params json.RawMessage) (string, json.RawMessage, bool) {
	return provcodex.NormalizeNotification(method, params)
}

// The small wire helpers live in codexwire.go
// (split for the 300-line house limit).
