// Gormlin-native; nothing ported.
//
// listener_gate.go is the pre-routing gate for the MCP path (project lead,
// 2026-11-01). The face has no caller credential, so it refuses the three
// things a web page can do to a localhost port: send an Origin (any browser
// request to another origin carries one), be addressed by a name other than the
// bound literal (DNS rebinding), and POST something other than JSON (which
// would skip the CORS preflight a face never answers). The /hook path passes
// the first two (gateBrowser) but not the Content-Type rule: hook clients
// (Claude Code's "type": "http" hook, a curl -d) are not bound to send
// application/json, and hook.go parses the body as JSON whatever it is labelled.
// A browser cannot reach /hook without an Origin or a foreign Host.
package toolface

import (
	"mime"
	"net/http"
	"strings"
)

// maxLoggedHeader bounds how much of an attacker-chosen header a receipt keeps.
const maxLoggedHeader = 128

// setBound records the literal address the listener actually got. Until it is
// set the gate refuses every request: a handler with no bound address cannot
// tell a rebinding request from a real one.
func (s *Server) setBound(address string) { s.bound.Store(&address) }

// gateRequest returns true when the request may proceed. On a refusal it has
// already written the response and logged the receipt.
func (s *Server) gateRequest(w http.ResponseWriter, r *http.Request) bool {
	if !s.gateBrowser(w, r) {
		return false
	}
	if r.Method == http.MethodPost {
		mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mediaType != "application/json" {
			return s.refuse(w, r, http.StatusUnsupportedMediaType, "content_type",
				"tool face refused: POST needs Content-Type application/json")
		}
	}
	return true
}

// gateBrowser refuses what a web page can aim at a localhost port: an Origin
// (every cross-origin browser request carries one) and a Host other than the
// bound literal (DNS rebinding). Every path passes it, /hook included.
func (s *Server) gateBrowser(w http.ResponseWriter, r *http.Request) bool {
	if origin := r.Header.Get("Origin"); origin != "" {
		return s.refuse(w, r, http.StatusForbidden, "origin_present",
			"tool face refused: Origin "+clip(origin)+" not allowed; this face serves local tools only, not web pages")
	}
	bound := s.bound.Load()
	if bound == nil || *bound == "" {
		return s.refuse(w, r, http.StatusServiceUnavailable, "no_bound_address",
			"tool face refused: it is not serving on a bound address")
	}
	if !faceHostAllowed(*bound, r) {
		return s.refuse(w, r, http.StatusForbidden, "host_mismatch",
			"tool face refused: Host "+clip(r.Host)+" is not the bound address "+*bound)
	}
	return true
}

func (s *Server) refuse(w http.ResponseWriter, r *http.Request, status int, cause, message string) bool {
	s.log().Info("tool face refused a request", "receipt", true, "decision", "refused", "cause", cause,
		"status", status, "method", r.Method, "face_id", s.opts.FaceID, "detail", message)
	http.Error(w, message, status)
	return false
}

func clip(value string) string {
	value = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return '?'
		}
		return r
	}, value)
	if len(value) > maxLoggedHeader {
		return value[:maxLoggedHeader] + "..."
	}
	return value
}
