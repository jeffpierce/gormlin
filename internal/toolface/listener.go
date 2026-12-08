// ported from the earlier implementation's MCP server HTTP transport.
// ported 2026-09-21
// seam adaptation: the served set is Gormlin's tools-contract *tools.Registry and
// the gate is Gormlin's tools.Policy, so the earlier implementation's Tool map, dynamic tool source
// and permissions.PermissionManager are gone from Options; the hook endpoint
// is mounted as a plain http.Handler (internal/toolface/hook.go's
// *HookHandler) instead of a *Server method, so this transport never imports
// internal/palace. The MCP protocol itself is now the official SDK's
// stateless streamable-HTTP handler (face_mcp_server.go); this file is the
// handler in front of it.
// The file is split for the 300-line bound along the original file's own
// internal boundaries: the transport here, the listener lifecycle in
// listener_bind.go (same header), and one face's construction in the Gormlin-native
// face_server.go.
// divergences: the earlier implementation's bearer check is NOT
// ported: v1 has no caller authentication, the origin allowlist is a
// DNS-rebinding defence and nothing else, and the per-face token is later
// hardening whose shape is reserved by keeping this one pre-routing gate point
// (see gateRequest) rather than by shipping an unused field. Dropped
// symbols: bearerAllowed/writeUnauthorized (reference only, not ported).
package toolface

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// HTTPHandler returns the face's HTTP endpoint, in this order: "/hook" is the
// UserPromptSubmit hook endpoint (hook.go), behind the gate's browser checks
// (Origin, Host); every other path passes the whole pre-routing gate and then
// speaks MCP, because a client POSTs to exactly the configured URL and a face
// is registered as a bare host:port, i.e. "/".
func (s *Server) HTTPHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/hook" {
			// Until 2026-12-07 /hook ran before any gate: a web page could
			// POST text/plain to it and, through DNS rebinding, read back the
			// Palace recall it returned.
			if !s.gateBrowser(w, r) {
				return
			}
			s.serveHook(w, r)
			return
		}
		if !s.gateRequest(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			// GET opens a legacy server-push stream and DELETE ends a session; a
			// stateless face does neither and the SDK answers 405 with Allow:
			// POST. Which clients try is the evidence for any push path, so each
			// method and user agent is recorded once.
			if s.seen.first("method|" + r.Method + "|" + clip(r.UserAgent())) {
				s.log().Info("tool face answered a non-POST request 405", "receipt", true,
					"method", r.Method, "user_agent", clip(r.UserAgent()), "status", http.StatusMethodNotAllowed)
			}
			s.sdk.ServeHTTP(w, r)
			return
		}
		s.servePost(w, r)
	})
}

func (s *Server) serveHook(w http.ResponseWriter, r *http.Request) {
	if s.opts.Hook == nil {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "this tool face does not serve the hook endpoint", http.StatusNotFound)
		return
	}
	// The hook never serves on a face where any database can resolve to
	// none. Checked per request against
	// the ACTIVE table, so an access-only edit that adds a none database
	// closes the hook at once, with no rebind.
	if snap := s.access.Load(); snap.access.HasNone() {
		s.log().Info("tool face refused /hook: a database on this face has access none", "receipt", true,
			"face_id", s.opts.FaceID, "decision", "refused", "access_revision", snap.revision,
			"access", accessSummary(snap.access))
		http.Error(w, "this tool face does not serve the hook endpoint while any database access is none", http.StatusForbidden)
		return
	}
	s.opts.Hook.ServeHTTP(w, r.WithContext(withHookFace(r.Context(), s.opts.FaceID)))
}

// batchRefusal is the answer to a JSON-RPC batch: batching left MCP in
// 2025-06-18, no supported client sends one, and a face refuses it whole for
// every revision rather than half-processing it.
const batchRefusal = `{"jsonrpc":"2.0","id":null,"error":{"code":-32600,"message":"JSON-RPC batch messages are not supported"}}` + "\n"

// defaultAccept is what a client that sends no Accept header gets: a face
// answers every POST with application/json (an event stream only for
// subscriptions/listen), and the SDK requires both types to be acceptable.
const defaultAccept = "application/json, text/event-stream"

func (s *Server) servePost(w http.ResponseWriter, r *http.Request) {
	body, ok := s.readBody(w, r)
	if !ok {
		return
	}
	if trimmed := bytes.TrimLeft(body, " \t\r\n"); len(trimmed) > 0 && trimmed[0] == '[' {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, batchRefusal)
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	if len(r.Header.Values("Accept")) == 0 {
		r.Header.Set("Accept", defaultAccept)
		if s.seen.first("accept|" + clip(r.UserAgent())) {
			s.log().Info("tool face supplied a missing Accept header", "receipt", true,
				"user_agent", clip(r.UserAgent()), "accept", defaultAccept)
		}
	}
	release := s.bridge.enter(r)
	defer release()
	s.sdk.ServeHTTP(w, r)
}

// readBody reads the whole body under the face's own bound, so an over-bound
// body is refused 413 naming the bound with the face's receipt, and the SDK is
// handed a body that is already complete.
func (s *Server) readBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, s.opts.MaxBodyBytes))
	if err == nil {
		return body, true
	}
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) || strings.Contains(err.Error(), "request body too large") {
		// Name the observed count and the bound, per the contract's
		// failure table: what arrived before the reader stopped is the bound
		// plus at least one byte.
		http.Error(w, "request body too large: read more than the "+
			strconv.FormatInt(s.opts.MaxBodyBytes, 10)+
			"-byte bound this face admits on a tools path", http.StatusRequestEntityTooLarge)
		s.log().Info("tool face refused an over-bound body", "receipt", true,
			"decision", "refused", "bound_bytes", s.opts.MaxBodyBytes, "status", http.StatusRequestEntityTooLarge)
		return nil, false
	}
	http.Error(w, "could not read request body: "+err.Error(), http.StatusBadRequest)
	return nil, false
}

// maxSightings bounds the set of once-per-key receipts a face process keeps,
// because user agents and client names are chosen by the caller.
const maxSightings = 64

// sightings remembers which keys already produced their one receipt.
type sightings struct {
	mu   sync.Mutex
	keys map[string]struct{}
}

// first reports whether key is new. Past the bound every key reads as seen,
// so the receipts stop rather than grow.
func (o *sightings) first(key string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if _, seen := o.keys[key]; seen || len(o.keys) >= maxSightings {
		return false
	}
	if o.keys == nil {
		o.keys = make(map[string]struct{})
	}
	o.keys[key] = struct{}{}
	return true
}
