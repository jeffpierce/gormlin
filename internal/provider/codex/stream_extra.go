package codex

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// observeExtra handles turn notifications outside the core text/tool/usage
// lifecycle. handled=false lets the loop record an unrecognized method.
func (e turnEmitter) observeExtra(msg InboundMessage) (bool, error) {
	switch msg.Method {
	case "error":
		return true, e.observeError(msg.Params)
	case "model/rerouted":
		return true, e.observeReroute(msg.Params)
	case notifyReasoningSummaryDelta, notifyReasoningTextDelta, notifyReasoningPartAdded:
		return true, e.observeReasoningDelta(msg.Method, msg.Params)
	case "turn/plan/updated":
		return true, e.observePlan(msg.Params)
	case "turn/diff/updated":
		var wire struct {
			Diff string `json:"diff"`
		}
		_ = json.Unmarshal(msg.Params, &wire)
		e.log.Debug("codex: turn diff updated", e.coordinates("diff_bytes", len(wire.Diff))...)
		return true, nil
	case "thread/compacted":
		e.log.Info("codex: native context compacted (legacy notification)", e.coordinates()...)
		e.record("context_compaction_notified")
		return true, nil
	case "item/plan/delta", "item/fileChange/outputDelta", "item/fileChange/patchUpdated",
		"item/commandExecution/terminalInteraction", "serverRequest/resolved", "thread/status/changed",
		"turn/moderationMetadata", "model/verification", "hook/started", "hook/completed":
		e.log.Debug("codex: turn observation", e.coordinates("method", msg.Method, "params_bytes", len(msg.Params))...)
		return true, nil
	case "guardianWarning", "warning":
		return true, e.observeWarning(msg.Method, msg.Params)
	case "model/safetyBuffering/updated":
		var wire struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(msg.Params, &wire)
		e.log.Warn("codex: provider turn warning", e.coordinates("method", msg.Method, "provider_message", providerSentence(wire.Message))...)
		e.record("turn_warning:" + msg.Method)
		return true, nil
	}
	return false, nil
}

// observeWarning shows Codex's own warning for this thread as a settled card
// ("Concise warning message for the user" in the app-server schema) and logs
// it. Warnings may carry only a threadId; threadWarning admits those.
func (e turnEmitter) observeWarning(method string, params json.RawMessage) error {
	var wire struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(params, &wire)
	text := providerSentence(wire.Message)
	e.log.Warn("codex: provider turn warning", e.coordinates("method", method, "provider_message", text, "shown", text != "")...)
	e.record("turn_warning:" + method)
	if text == "" {
		return nil
	}
	card := statusCard{}
	if err := e.a.openStatusCard(e.sink, e.seq, e.messageID, &card, statusCardID("codex-warning"),
		"Codex warning", map[string]any{"method": method}); err != nil {
		return err
	}
	return e.a.closeStatusCard(e.sink, e.seq, e.messageID, &card, "Codex says: "+text)
}

// threadWarning admits a warning addressed to this turn's thread that carries
// no turn id (the broker routes such warnings to the thread's dispatch).
func threadWarning(msg InboundMessage, session *seam.ProviderSession) bool {
	if msg.Request || msg.ID != nil || (msg.Method != "warning" && msg.Method != "guardianWarning") {
		return false
	}
	var identity struct {
		ThreadID string `json:"threadId"`
		TurnID   string `json:"turnId"`
	}
	return json.Unmarshal(msg.Params, &identity) == nil && identity.ThreadID == session.ProviderSessionID &&
		(identity.TurnID == "" || identity.TurnID == session.ProviderTurnID)
}

// Codex can compact its own context mid-turn. The card makes the meter's
// drop explainable at the moment it happens.
func (e turnEmitter) startCompaction(itemID string) error {
	e.log.Info("codex: native context compaction started", e.coordinates("item_id", itemID)...)
	return e.a.openStatusCard(e.sink, e.seq, e.messageID, &e.signals.compaction, statusCardID("codex-compaction"),
		"Codex compacting context", map[string]any{"item_id": itemID})
}

func (e turnEmitter) finishCompaction(itemID string) error {
	if !e.signals.compaction.open {
		if err := e.a.openStatusCard(e.sink, e.seq, e.messageID, &e.signals.compaction, statusCardID("codex-compaction"),
			"Codex compacting context", map[string]any{"item_id": itemID}); err != nil {
			return err
		}
	}
	return e.a.closeStatusCard(e.sink, e.seq, e.messageID, &e.signals.compaction,
		"Codex compacted its own context to keep this conversation within the model window. The context meter refreshes on the next usage report.")
}

// failure names why a turn failed: turn.error first, then the last
// non-retry error notification, then the last retry notification (the cause
// the retry card already showed), else an explicit "unreported" cause.
func (e turnEmitter) failure(status string, raw json.RawMessage) error {
	if status != "failed" {
		return nil
	}
	observed, ok := decodeTurnError(raw)
	source := "turn.error"
	if !ok && e.signals.lastError != nil {
		observed, ok, source = *e.signals.lastError, true, "error_notification"
	}
	if !ok && e.signals.lastRetry != nil {
		observed, ok, source = *e.signals.lastRetry, true, "retry_notification"
	}
	if !ok {
		observed, source = codexTurnError{Reason: "unreported"}, "none"
	}
	e.log.Warn("codex: turn failed", e.coordinates("reason", observed.Reason, "http_status", observed.HTTPStatus,
		"cause_source", source, "retries", e.signals.retries, "provider_message", observed.Message)...)
	e.record("turn_failed:" + observed.Reason)
	return newTurnFailure(observed, e.signals.retries)
}
