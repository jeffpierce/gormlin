// ported from the earlier implementation's MCP server HTTP transport.
// ported 2026-09-21
// seam adaptation: split from listener.go for the 300-line bound along the
// original file's own internal boundary — the transport handler above, the
// listener lifecycle here. Both parts carry this header.
// divergences: Start validates the address shape through
// seam.ValidateFaceListen before it binds; the operator may explicitly select
// a non-loopback interface. The earlier implementation trusted its caller. The bound address is reported to
// the caller (StartOn's Addr) because a face may be configured with port 0.
package toolface

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/egress"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// bindShutdownTimeout bounds a stop: in-flight calls finish or are cancelled
// explicitly, never left to hold the port open indefinitely.
const bindShutdownTimeout = 3 * time.Second

// Listening is one bound listener: the address it actually got and the stop
// function that releases it. Stop is idempotent (http.Server.Shutdown is), and
// the caller must not separately Close a listener it handed to StartOn.
type Listening struct {
	Address string
	Stop    func()
}

// Start validates addr, listens on it, and serves until the returned
// Listening.Stop is called. Listening happens SYNCHRONOUSLY, so an occupied
// port surfaces here at bring-up rather than as a background log line after
// boot has claimed success.
//
// Unlike the earlier implementation's Start, this one reports the address it actually bound,
// so "127.0.0.1:0" is usable: the caller learns the port it got and can tell
// a client where to dial. That is the whole reason the earlier implementation needed a
// separate StartOn, which is kept below for a caller that binds its own
// listener.
func (s *Server) Start(addr string) (Listening, error) {
	if err := seam.ValidateFaceBind(seam.FaceConfig{Label: s.opts.Label, Listen: addr, AllowRemote: s.opts.AllowRemote}); err != nil {
		return Listening{}, err
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return Listening{}, fmt.Errorf("tool face %s could not listen on %s: %w", s.opts.Label, addr, err)
	}
	return s.StartOn(ln), nil
}

// StartOn serves on an ALREADY-BOUND listener and never fails: the one
// fallible step, claiming the port, has already happened in the caller. That
// is the entire point — a caller that binds 127.0.0.1:0 itself can read
// ln.Addr() for the assigned port BEFORE any request can arrive, then hand the
// listener over here.
//
// Stop shuts the server down gracefully, which closes ln.
func (s *Server) StartOn(ln net.Listener) Listening {
	lifetime, cancelLifetime := context.WithCancel(context.Background())
	// Every request context carries the lifetime it was served under, so a
	// cancelled call can say the face was stopping (face_cancel_bridge.go).
	base := context.WithValue(lifetime, lifetimeKey{}, lifetime)
	var active atomic.Int64
	handler := s.HTTPHandler()
	srv := &http.Server{
		BaseContext: func(net.Listener) context.Context { return base },
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			active.Add(1)
			defer active.Add(-1)
			handler.ServeHTTP(w, r)
		}),
		ReadHeaderTimeout: 10 * time.Second,
	}
	address := ln.Addr().String()
	// The port is Gormlin's own: agent egress must never reach it.
	unregisterPort := egress.RegisterListener(ln.Addr())
	s.setBound(address)
	log := s.log().With("address", address)
	go func() {
		if serveErr := srv.Serve(ln); serveErr != nil && serveErr != http.ErrServerClosed {
			log.Error("tool face serve loop ended", "effect", "face_stopped_serving", "err", serveErr)
		}
	}()
	// The role watch lives exactly as long as this listener (face_mcp_watch.go).
	stopWatch := s.startRoleWatch()
	log.Info("tool face listening", "receipt", true, "families", s.familiesNow().families, "hook", s.opts.Hook != nil,
		"role", s.opts.Role, "loopback", seam.FaceListenIsLoopback(address), "allow_remote", s.opts.AllowRemote)
	var once sync.Once
	return Listening{Address: address, Stop: func() {
		once.Do(func() {
			// First, so nothing reconciles while the listener is going away;
			// stopWatch returns only after the watch goroutine has ended.
			stopWatch()
			ctx, cancel := context.WithTimeout(context.Background(), bindShutdownTimeout)
			defer cancel()
			// An open subscriptions/listen stream never ends by itself, so the
			// SDK sessions are closed first; otherwise every stop with a
			// listening client would wait out the whole bound.
			sessions := s.closeSessions()
			shutdownErr := srv.Shutdown(ctx)
			// Shutdown bounds the grace period, not handler execution. Explicitly
			// cancel every request lifetime and close remaining connections afterward.
			cancelLifetime()
			closeErr := srv.Close()
			unregisterPort()
			remaining := active.Load()
			if shutdownErr != nil || closeErr != nil || remaining != 0 {
				log.Warn("tool face shutdown cancellation issued", "receipt", true,
					"effect", "listener_closed_requests_cancelled", "active_handlers", remaining,
					"shutdown_error", shutdownErr, "close_error", closeErr)
			}
			log.Info("tool face listener stopped", "receipt", true, "active_handlers", remaining,
				"requests_cancelled", true, "mcp_sessions_closed", sessions)
		})
	}}
}
