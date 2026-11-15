package codex

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The app-server reports a context-window failure as TurnError.codexErrorInfo
// "contextWindowExceeded" (codex-rs app-server-protocol v2 shared.rs:
// CodexErrorInfo::ContextWindowExceeded under serde rename_all camelCase; a
// unit variant is a string, a variant with data an object keyed by its name).
// It arrives on turn/completed as turn.status "failed" with turn.error, and on
// the separate "error" notification {error: TurnError, willRetry, threadId,
// turnId} (v2 notification.rs ErrorNotification). The name is compared
// without case so a renamed casing cannot hide it.
//
// Codex compacts natively: auto-compaction runs before sampling once usage
// passes the model's limit, and on ContextWindowExceeded codex-rs marks the
// thread's usage full (core/src/session/turn.rs set_total_tokens_full), so the
// next turn compacts before it samples. Gormlin therefore names the failure and
// does not replay the turn: the remote thread already holds its input.
const codexContextWindowExceeded = "contextWindowExceeded"

type turnErrorWire struct {
	CodexErrorInfo json.RawMessage `json:"codexErrorInfo"`
}

type turnCompletedWire struct {
	Turn struct {
		Status string         `json:"status"`
		Error  *turnErrorWire `json:"error"`
	} `json:"turn"`
}

// turnErrorNote remembers a final (willRetry false) "error" notification's
// context-window classification for the turn/completed that follows it. Only
// the closed codexErrorInfo is read; the message text is never kept.
type turnErrorNote struct{ contextWindowExceeded bool }

// observe reports whether msg was the "error" notification it consumed.
func (n *turnErrorNote) observe(log *slog.Logger, method string, params json.RawMessage) bool {
	if method != notifyError {
		return false
	}
	var p struct {
		Error     *turnErrorWire `json:"error"`
		WillRetry bool           `json:"willRetry"`
	}
	if json.Unmarshal(params, &p) != nil || p.Error == nil {
		log.Debug("codex: error notification without a turn error", "method", method)
		return true
	}
	overflow := contextWindowExceeded(p.Error.CodexErrorInfo)
	if overflow && !p.WillRetry {
		n.contextWindowExceeded = true
	}
	log.Info("codex: error notification observed", "will_retry", p.WillRetry, "context_window_exceeded", overflow)
	return true
}

// decodeTurnCompleted returns the terminal status and whether the turn failed
// because the thread exceeded the model's context window, from turn.error or,
// when turn/completed carries none, from the turn's final error notification.
func decodeTurnCompleted(params json.RawMessage, note turnErrorNote) (string, bool, error) {
	var p turnCompletedWire
	if err := json.Unmarshal(params, &p); err != nil {
		return "", false, err
	}
	if p.Turn.Status != "failed" {
		return p.Turn.Status, false, nil
	}
	if p.Turn.Error == nil || len(bytes.TrimSpace(p.Turn.Error.CodexErrorInfo)) == 0 || string(bytes.TrimSpace(p.Turn.Error.CodexErrorInfo)) == "null" {
		return p.Turn.Status, note.contextWindowExceeded, nil
	}
	return p.Turn.Status, contextWindowExceeded(p.Turn.Error.CodexErrorInfo), nil
}

func contextWindowExceeded(raw json.RawMessage) bool {
	info := bytes.TrimSpace(raw)
	var name string
	if json.Unmarshal(info, &name) == nil {
		return strings.EqualFold(name, codexContextWindowExceeded)
	}
	var variant map[string]json.RawMessage
	if json.Unmarshal(info, &variant) == nil {
		for key := range variant {
			if strings.EqualFold(key, codexContextWindowExceeded) {
				return true
			}
		}
	}
	return false
}

// nativeTurnOverflow replaces the generic remote-turn failure with the one
// typed context-overflow error and its Codex-specific next step.
func nativeTurnOverflow(log *slog.Logger, req seam.DispatchRequest, out seam.DispatchOutcome, err error, overflowed bool) (seam.DispatchOutcome, error) {
	if !overflowed || out.TerminalEventType != seam.StreamMessageFailed {
		return out, err
	}
	overflow := seam.ContextOverflow{Provider: "codex", ProviderCode: codexContextWindowExceeded}
	typed := seam.NewContextOverflowError("codex.app-server", overflow,
		"Codex reported that this thread is longer than "+provider.ModelPossessive(req.Binding.VendorModelID)+
			" context window. Send a follow-up with the same account and model to resume this thread so Codex can compact it before its next turn, or use /compact if it repeats. The failed turn's input is already in the thread.")
	typed.UnderlyingCause.ProviderStatus = "turn/completed:failed"
	out.Failure = &typed
	log.Info("codex: context overflow classified", "receipt", true, "model", req.Binding.VendorModelID,
		"provider_code", codexContextWindowExceeded, "recovery", "provider_native_compaction_next_turn")
	if err == nil {
		return out, typed
	}
	return out, errors.Join(typed, err)
}
