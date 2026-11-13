// ported from gormlin-app internal/mcp/server/http.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: the served set is W's tools-contract *tools.Registry and
// the gate is W's tools.Policy, so the quarry's Tool map, dynamic tool source
// and permissions.PermissionManager are gone from Options; the hook endpoint
// is mounted as a plain http.Handler (internal/toolface/hook.go's
// *HookHandler) instead of a *Server method, so this transport never imports
// internal/palace.
// The file is split for the 300-line bound along the quarry file's own
// internal boundaries: the transport here, the listener lifecycle in
// listener_bind.go (same header), and one face's construction in the W-native
// face_server.go.
// divergences: R2 (the project lead's Palace ruling 2) the quarry's bearer check is NOT
// ported: v1 has no caller authentication, the origin allowlist is a
// DNS-rebinding defence and nothing else, and the per-face token is later
// hardening whose shape is reserved by keeping this one pre-routing gate point
// (see gateRequest) rather than by shipping an unused field. Dropped quarry
// symbols: bearerAllowed/writeUnauthorized (bearer_auth.go, reference only,
// not ported).
package toolface

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// HTTPHandler returns the streamable HTTP endpoint. "/hook" is the
// UserPromptSubmit hook endpoint (hook.go); every other path speaks MCP,
// because a client POSTs to exactly the configured URL and this face is
// registered as a bare host:port, i.e. "/".
func (s *Server) HTTPHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/hook" {
			if s.opts.Hook == nil {
				w.Header().Set("Allow", http.MethodPost)
				http.Error(w, "this tool face does not serve the hook endpoint", http.StatusNotFound)
				return
			}
			// The hook never serves on a face where any database can resolve to
			// none (palace-face-access.md section 3). Checked per request against
			// the ACTIVE table, so an access-only edit that adds a none database
			// closes the hook at once, with no rebind.
			if snap := s.access.Load(); snap.access.HasNone() {
				s.log().Info("tool face refused /hook: a database on this face has access none", "receipt", true,
					"face_id", s.opts.FaceID, "decision", "refused", "access_revision", snap.revision,
					"access", accessSummary(snap.access))
				http.Error(w, "this tool face does not serve the hook endpoint while any database access is none", http.StatusForbidden)
				return
			}
			s.opts.Hook.ServeHTTP(w, r)
			return
		}
		if !s.gateRequest(w, r) {
			return
		}
		switch r.Method {
		case http.MethodPost:
			s.handlePost(w, r)
		case http.MethodGet, http.MethodDelete:
			// GET opens a server-push SSE stream, DELETE ends a session;
			// this face does neither. 405 is the spec-sanctioned answer.
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed: this MCP server is POST-only", http.StatusMethodNotAllowed)
		default:
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
}

func (s *Server) handlePost(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, s.opts.MaxBodyBytes))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) || strings.Contains(err.Error(), "request body too large") {
			// Name the observed count and the bound, per the contract's
			// failure table. tooBig.Limit is the bound the reader enforced;
			// the observed count is what arrived before it stopped, which is
			// the bound plus at least one byte.
			http.Error(w, "request body too large: read more than the "+
				strconv.FormatInt(s.opts.MaxBodyBytes, 10)+
				"-byte bound this face admits on a tools path", http.StatusRequestEntityTooLarge)
			s.log().Info("tool face refused an over-bound body", "receipt", true,
				"decision", "refused", "bound_bytes", s.opts.MaxBodyBytes, "status", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "could not read request body: "+err.Error(), http.StatusBadRequest)
		return
	}

	if strings.HasPrefix(strings.TrimSpace(string(body)), "[") {
		// JSON-RPC batching was removed from MCP in 2025-06-18 and no
		// supported client sends it; refuse explicitly instead of
		// half-processing.
		writeJSON(w, http.StatusBadRequest,
			errorResponse(nil, codeInvalidRequest, "JSON-RPC batch messages are not supported"))
		return
	}

	resp := s.HandleMessage(r.Context(), body)
	if resp == nil {
		// Notification: acknowledged, no body.
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// writeJSON is this package's one outbound serialization step.
// SetEscapeHTML(false) is deliberate and carried from the quarry: the default
// escapeHTML=true rewrites '<', '>' and '&' into six-byte escapes in every
// string field, which is transparent to a conforming parser but pointlessly
// mangles readable tool output, and this content is never embedded in
// HTML/JS. Encode's trailing newline is harmless streamed to a ResponseWriter.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		slog.Default().With(seam.LogKeyModule, moduleMCP).Debug("tool face response write failed", "err", err)
	}
}
