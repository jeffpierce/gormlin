package alerts

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// WindowFocus raises the host's own window and returns the window state it read
// back afterward. It is the existing shell window-state path; this package never
// talks to a native window itself.
type WindowFocus func() (string, error)

// activationState is the host's most recent resolved activation.
type activationState struct {
	mu       sync.RWMutex
	session  seam.OpaqueID
	sequence int64
	current  *seam.AlertActivation
}

func (s *activationState) publish(resolved seam.AlertActivation) seam.AlertActivation {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.session == "" {
		s.session = seam.NewOpaqueID()
	}
	s.sequence++
	resolved.SessionID = s.session
	resolved.Sequence = s.sequence
	copied := resolved
	s.current = &copied
	return resolved
}

func (s *activationState) read() *seam.AlertActivation {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.current == nil {
		return nil
	}
	copied := *s.current
	return &copied
}

// SetWindowFocus supplies the shell focus path. Composition owns the window, so
// the authority is handed the verb rather than reaching for an HWND.
func (a *Authority) SetWindowFocus(focus WindowFocus) {
	if a != nil {
		a.focus = focus
	}
}

// Activate resolves one OS notification activation.
//
// Two things happen, in this order, and both are reported honestly:
//
//  1. The window is raised through the shell's own window-state path, and the
//     state Windows reported afterward is recorded. A focus failure does not
//     abandon the activation: the operator still needs to know what happened to
//     the event they clicked.
//  2. The activation identity is resolved to an exact target. A hold that has
//     been ruled, cancelled or replaced by a later generation is reported as
//     settled or replaced with the generation the notification carried and the
//     one the host holds now. No neighbouring event is ever substituted.
//
// The resolved activation is published on the alerts read projection with a
// monotonic sequence, which is how the surface knows it has not acted on this
// one yet.
func (a *Authority) Activate(ctx context.Context, uri string) (seam.AlertActivation, error) {
	if a == nil || a.store == nil {
		return seam.AlertActivation{}, fmt.Errorf("alerts: host authority unavailable")
	}
	received := time.Now().UTC().Format(time.RFC3339Nano)
	parsed, parseErr := ParseActivation(uri)
	if parseErr == nil && parsed.ProfileRoot != "" && a.store.homes != nil && a.store.homes.Files != nil {
		actual, named := filepath.Clean(a.store.homes.Files.Root()), filepath.Clean(parsed.ProfileRoot)
		matches := actual == named
		if runtime.GOOS == "windows" {
			matches = strings.EqualFold(actual, named)
		}
		if !matches {
			a.log.Warn("alerts activation rejected", "module", "alerts", "receipt", true, "cause", "profile_mismatch", "effect", "notification_did_not_open_another_profile")
			return seam.AlertActivation{}, fmt.Errorf("alerts: notification belongs to another profile")
		}
	}
	focus, focusErr := a.focusWindow()
	if parseErr != nil {
		// The identity could not be read, so no event can be named. The refusal
		// is published as an unresolvable activation rather than dropped, and it
		// carries no fragment of the URI: an unparsed URI is untrusted input.
		resolved := a.activation.publish(seam.AlertActivation{
			Target: seam.AlertActivationUnavailable, ReceivedAt: received, WindowFocus: focus,
			Reason: "The activation identity could not be read.",
		})
		a.log.Warn("alerts activation rejected", "module", "alerts", "receipt", true,
			"effect", "the notification click was ignored; no conversation was opened",
			"activation_sequence", resolved.Sequence, "uri_bytes", len(uri),
			"window_focus", focus, "error_type", "activation_identity", "error", parseErr.Error())
		return resolved, parseErr
	}
	resolved, resolveErr := a.store.ResolveActivation(ctx, parsed)
	resolved.ReceivedAt, resolved.WindowFocus = received, focus
	published := a.activation.publish(resolved)
	attrs := []any{"module", "alerts", "receipt", true,
		"activation_sequence", published.Sequence, "event_id", published.EventID,
		"event_kind", string(published.EventKind), "hold_id", published.HoldID,
		"hold_generation", published.HoldGeneration,
		"current_hold_generation", published.CurrentHoldGeneration,
		"hold_state", published.HoldState, "policy_park_id", published.PolicyParkID,
		"operation_id", published.OperationID, "conversation_id", published.ConversationID, "target", string(published.Target),
		"toast_tag", (ToastNotice{ProfileRoot: parsed.ProfileRoot, Event: seam.AlertEvent{ID: published.EventID}}).Tag(), "uri_bytes", parsed.URIBytes,
		"window_focus", focus}
	if focusErr != nil {
		attrs = append(attrs, "focus_error_type", fmt.Sprintf("%T", focusErr), "focus_error", focusErr.Error())
	}
	if resolveErr != nil {
		attrs = append(attrs, "effect", "the notification click did not open its target", "error_type", "activation_resolution", "error", resolveErr.Error())
		a.log.Warn("alerts activation unresolved", attrs...)
		return published, resolveErr
	}
	a.log.Info("alerts activation resolved", attrs...)
	return published, focusErr
}

// CurrentActivation is the most recent resolved activation, or nil.
func (a *Authority) CurrentActivation() *seam.AlertActivation {
	if a == nil {
		return nil
	}
	return a.activation.read()
}

// focusWindow raises the window and reports the state actually read back. An
// unwired focus path is named as such; it never reports a window state this
// process did not observe.
func (a *Authority) focusWindow() (string, error) {
	if a == nil || a.focus == nil {
		return "unwired", nil
	}
	observed, err := a.focus()
	if observed == "" {
		observed = "unsupported"
	}
	return observed, err
}
