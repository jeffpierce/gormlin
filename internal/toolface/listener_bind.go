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
	srv := &http.Server{
		Handler:           s.HTTPHandler(),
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
	log.Info("tool face listening", "receipt", true, "families", s.opts.Families, "hook", s.opts.Hook != nil,
		"role", s.opts.Role, "loopback", seam.FaceListenIsLoopback(address), "allow_remote", s.opts.AllowRemote)
	var once bool
	return Listening{Address: address, Stop: func() {
		unregisterPort()
		ctx, cancel := context.WithTimeout(context.Background(), bindShutdownTimeout)
		defer cancel()
		if shutdownErr := srv.Shutdown(ctx); shutdownErr != nil {
			log.Warn("tool face shutdown incomplete", "effect", "connections_may_linger", "err", shutdownErr)
		}
		if !once {
			once = true
			log.Info("tool face stopped", "receipt", true)
		}
	}}
}
