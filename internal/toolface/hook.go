// ported from the earlier implementation's MCP server hook handler.
// ported 2026-09-21
// seam adaptation: this file is the hook endpoint's HANDLER LOGIC only
// (payload parsing, keyframe rendering, whiff rendering, session
// habituation, response assembly) — not the HTTP/MCP server (listener,
// JSON-RPC dispatch, tools/list, tools/call, origin allowlist), which
// a separate owner handles (the HTTP/MCP server is later work). Hook is
// exposed as a plain net/http.HandlerFunc-shaped method
// (HookHandler.ServeHTTP) so the server owner mounts it at POST /hook on
// the shared listener; see the request this leaf records for that wiring.
// The earlier implementation's *Server-scoped fields (s.opts.Hook, s.whiffMu, s.whiffSeen)
// are replaced by HookHandler's own fields, since this leaf owns none of
// *Server. Its `Recaller` interface and `MemoryWhiff` do not port
// (see whiff_render.go's header); whiffs are produced through the
// WhiffService interface below, backed in production by the internal/palace
// whiff pipeline through a recall seam service — both currently blocked on
// other leaves, see this leaf's blocked/request list. The agent-activity
// block (DiscoverAgentActivity/FormatAgentActivity in the earlier
// implementation) is dropped: it is not carried in v1.
// divergences: the hook body bound is undecided; HookBodyBoundBytes
// defaults to 1 MiB hard per the contract's stated default, refusing 413
// with the observed count and the bound. The memory operator's own mutate
// allowance is unchanged and unrelated to this constant. Whiff
// admission belongs to palace-tool-face; recall consumes candidates.
package toolface

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/palace"
)

// Hook behavior defaults. Deliberately constants, not config, until real
// use shows which knobs matter: the hook must work zero-config first.
const (
	// HookBodyBoundBytes is the hook path's own, much smaller body bound —
	// the project lead's to settle. Default until decided: 1 MiB per hook body,
	// hard. This is a named constant behind (eventually) the configuration
	// authority's reader, so a ruling changes
	// a value rather than a code path; nothing here reads
	// palace.tool_face's config yet because that wiring belongs to the
	// server owner (see this leaf's requests).
	HookBodyBoundBytes = 1 << 20

	// DefaultHookRecallLimit is the historical knob name kept for parity with
	// the earlier implementation's HookOptions shape. IT IS NOT A CAP: this path renders
	// whatever WhiffPayload.Hits the upstream Whiff call already produced and
	// applies no numeric cap of its own. The one rendered cap is
	// palace.WhiffMaxHits = 5, enforced once by the pipeline's pack stage
	// (2026-09-22: "One number, one stage"), which also closed the
	// earlier 3-vs-5 contradiction this comment used to point at.
	DefaultHookRecallLimit = 3

	// DefaultHookMinPromptLen skips recall for trivially short prompts
	// ("ok", "yes", "do it") whose embedding would only surface noise.
	// A 16-byte minimum prompt length, below which recall is skipped.
	DefaultHookMinPromptLen = 16

	// DefaultHookHabituation is how long an already-injected whiff stays
	// suppressed for the same session: a
	// 20-minute per-session habituation window keyed session plus database
	// plus memory id, applied after admission so a suppressed candidate
	// never burns its one showing. A fresh session has a fresh nose.
	DefaultHookHabituation = 20 * time.Minute

	// DefaultHookTimeout bounds the hook handler's own work (the keyframe, the
	// transcript read), comfortably under Claude Code's 30s hook timeout so this
	// face decides what degrades, not the client's deadline. It never wraps the
	// whiff: an embedding request is bounded only by the operator's embedding
	// timeout, where the request is made (internal/palace/embedding_http.go).
	DefaultHookTimeout = 10 * time.Second
)

// WhiffService produces the involuntary-recall whiff payload for one
// prompt. Its production implementation is a recall seam service wrapping
// the internal/palace whiff pipeline (whiff_pipeline.go); neither exists
// yet in this worktree (see this leaf's blocked/request list) — recall's
// own arms and the authority stage the pipeline composes have not landed.
// A nil WhiffService on HookOptions disables whiffs entirely; the keyframe
// still renders, matching the earlier implementation's Recaller-nil behavior.
type WhiffService interface {
	Whiff(ctx context.Context, prompt string) (palace.WhiffPayload, error)
}

// HookOptions configures the /hook endpoint. Zero value = keyframe only;
// zero-valued knobs mean the Default* constants above.
type HookOptions struct {
	// Build is the composed running binary version, never client supplied.
	Build string
	// Whiff supplies involuntary-recall whiffs. Nil disables whiffs; the
	// keyframe still renders.
	Whiff WhiffService
	// WhiffLimit is the earlier implementation's knob name. 0 = default. It caps nothing: see
	// DefaultHookRecallLimit. palace.WhiffMaxHits is the one rendered cap.
	WhiffLimit int
	// MinPromptLen skips recall for shorter prompts. 0 = default.
	MinPromptLen int
	// Habituation is the per-session re-injection suppression window.
	// 0 = default; negative disables habituation.
	Habituation time.Duration
	// BodyBoundBytes overrides HookBodyBoundBytes. 0 = default.
	BodyBoundBytes int64
	// TranscriptRoots are the directories a transcript_path may sit under.
	// Nil means DefaultTranscriptRoots.
	TranscriptRoots []string
}

func (h HookOptions) minPromptLen() int {
	if h.MinPromptLen > 0 {
		return h.MinPromptLen
	}
	return DefaultHookMinPromptLen
}

func (h HookOptions) habituation() time.Duration {
	if h.Habituation != 0 {
		return h.Habituation
	}
	return DefaultHookHabituation
}

func (h HookOptions) bodyBound() int64 {
	if h.BodyBoundBytes > 0 {
		return h.BodyBoundBytes
	}
	return HookBodyBoundBytes
}

// hookPayload, its parsing methods, and the hookResponse wire shape live in
// hook_payload.go, split out for the 300-line bound.

// HookHandler serves POST /hook. It owns no durable bytes: its only state
// is the process-local session habituation table (whiff_render.go's
// sessionHabituation), bounded by live sessions and lost on restart by
// design. The server owner mounts ServeHTTP at "/hook" on the shared
// listener; see this leaf's requests for that wiring.
type HookHandler struct {
	Opts HookOptions

	habituation *SessionHabituation
}

// NewHookHandler constructs a ready-to-mount hook handler.
func NewHookHandler(opts HookOptions) *HookHandler {
	return &HookHandler{Opts: opts, habituation: NewSessionHabituation()}
}

// ServeHTTP implements http.Handler for POST /hook.
func (h *HookHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed: the hook endpoint is POST-only", http.StatusMethodNotAllowed)
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, h.Opts.bodyBound()))
	if err != nil {
		// http.MaxBytesReader wraps the error as *http.MaxBytesError since
		// Go 1.19; string-match the boundary case defensively as well so an
		// older/newer stdlib still reports 413 rather than a bare 400.
		if isMaxBytesError(err) {
			http.Error(w, fmt.Sprintf("request body too large: exceeds the %d-byte hook body bound", h.Opts.bodyBound()), http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "could not read request body: "+err.Error(), http.StatusBadRequest)
		return
	}

	var payload hookPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		http.Error(w, "could not parse hook payload: "+err.Error(), http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), DefaultHookTimeout)
	defer cancel()

	now := time.Now()
	var blocks []string
	var hits []hookHitIdentity

	// Keyframe: best-effort, never fatal.
	transcript := ""
	if payload.TranscriptPath != "" {
		roots := h.Opts.TranscriptRoots
		if roots == nil {
			var rootsErr error
			if roots, rootsErr = DefaultTranscriptRoots(); rootsErr != nil {
				slog.WarnContext(ctx, "hook: transcript roots unavailable", "effect", "hook_request_failed", "module", "palace.toolface.hook", "err", rootsErr)
				http.Error(w, rootsErr.Error(), http.StatusInternalServerError)
				return
			}
		}
		resolved, pathErr := ValidateTranscriptPath(payload.TranscriptPath, roots)
		switch {
		case errors.Is(pathErr, os.ErrNotExist):
			// No transcript yet: the keyframe renders without one.
		case pathErr != nil:
			slog.WarnContext(ctx, "hook: transcript_path refused", "effect", "hook_request_refused", "module", "palace.toolface.hook",
				"session", payload.SessionID, "cause", pathErr.Error())
			http.Error(w, pathErr.Error(), http.StatusBadRequest)
			return
		default:
			transcript = resolved
		}
	}
	kf, kfErr := ParseTranscriptKeyframe(transcript)
	if kfErr != nil {
		slog.DebugContext(ctx, "hook: keyframe parse failed", "module", "palace.toolface.hook", "err", kfErr)
	}
	if level := payload.effortLevel(); level != "" {
		if kf == nil {
			kf = &TranscriptKeyframe{}
		}
		kf.Effort = level
	}
	// Codex supplies the active model directly on every hook invocation.
	// Prefer it over the transcript, which describes an earlier request
	// when the user changes models between turns.
	if payload.Model != "" {
		if kf == nil {
			kf = &TranscriptKeyframe{Harness: "Codex"}
		}
		kf.Model = payload.Model
	}
	if kf != nil || kfErr == nil {
		blocks = append(blocks, FormatKeyframe(kf, now, h.Opts.Build))
	}

	// Whiffs: only for real prompts, only above the pipeline's own
	// admission, only when not recently shown to this session
	// (habituation), never fatal.
	// A handler deadline never wraps the whiff: the request's own lifetime
	// (the harness hanging up) is the only cancellation, so no deadline of this
	// endpoint's cuts a Palace embedding request short. The wait is reported by
	// the whiff's own INFO line, not by this endpoint.
	if prompt := payload.promptText(); h.Opts.Whiff != nil && len(prompt) >= h.Opts.minPromptLen() {
		whiffPayload, werr := h.Opts.Whiff.Whiff(r.Context(), prompt)
		if werr != nil {
			slog.DebugContext(ctx, "hook: whiff failed", "module", "palace.toolface.hook", "err", werr)
		}
		kept := h.habituation.Filter(payload.SessionID, whiffPayload.Hits, h.Opts.habituation(), now)
		if block := FormatWhiffs(kept); block != "" {
			blocks = append(blocks, block)
			hits = hookIdentities(kept)
		}
	}

	injected := strings.Join(blocks, "\n\n")

	// Unconditional identity-only receipt: session, block count, rendered
	// character count. The rendered TEXT appears only under the
	// palace.toolface.hook debug module; this line
	// never carries prompt text, transcript bytes, or memory content.
	slog.Info("hook: injected", "module", "palace.toolface.hook", "session", payload.SessionID,
		"receipt", true, "chars", len(injected), "blocks", len(blocks),
		"hits", hits, "face", hookFaceFrom(ctx), "operation_id", nextHookOperation())
	slog.DebugContext(ctx, "hook: injected context", "module", "palace.toolface.hook",
		"session", payload.SessionID, "context", injected)

	hookWriteJSON(w, http.StatusOK, hookResponse{
		HookSpecificOutput: hookSpecificOutput{
			HookEventName:     "UserPromptSubmit",
			AdditionalContext: injected,
		},
	})
}

// hookWriteJSON is the hook path's JSON writer, with no HTML escaping: the
// contract keeps the hook's injected context free of six-byte escapes. The MCP
// path's encoding belongs to the SDK and is not this writer's.
func hookWriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func isMaxBytesError(err error) bool {
	// http.MaxBytesError's Error() text is stable across Go versions
	// ("http: request body too large"); matched by substring rather than
	// type-asserted so this file has no minimum-Go-version coupling to the
	// exported error type's introduction.
	return err != nil && strings.Contains(err.Error(), "request body too large")
}
