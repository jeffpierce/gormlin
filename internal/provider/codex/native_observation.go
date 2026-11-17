package codex

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func nativeStartedDelta(call seam.ToolCall) *seam.Content {
	return &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse, ToolCall: &call}}}
}

func nativeCompletedDelta(result seam.ToolResult) *seam.Content {
	return &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolResult, ToolResult: &result}}}
}

func (a *Adapter) emitToolStarted(sink seam.StreamSink, seq *int64, messageID seam.OpaqueID, call seam.ToolCall, itemID *string, delta *seam.Content) error {
	return a.emitWithToolEvent(sink, seq, messageID, seam.StreamToolStarted, delta, itemID,
		&seam.ToolStreamPayload{ToolCallID: call.ID, Name: call.Name, Arguments: call.Arguments})
}

func (a *Adapter) emitToolCompleted(sink seam.StreamSink, seq *int64, messageID seam.OpaqueID, result seam.ToolResult, itemID *string, delta *seam.Content) error {
	return a.emitWithToolEvent(sink, seq, messageID, seam.StreamToolCompleted, delta, itemID,
		&seam.ToolStreamPayload{ToolCallID: result.ToolCallID, Result: &result})
}

func (a *Adapter) emitToolProgress(sink seam.StreamSink, seq *int64, messageID seam.OpaqueID, itemID *string, note string, delta *seam.Content) error {
	return a.emitWithToolEvent(sink, seq, messageID, seam.StreamToolProgress, delta, itemID,
		&seam.ToolStreamPayload{ToolCallID: seam.OpaqueID(*itemID), Note: note})
}

func (a *Adapter) emitWithToolEvent(sink seam.StreamSink, seq *int64, messageID seam.OpaqueID, eventType seam.StreamEventType,
	delta *seam.Content, itemID *string, payload *seam.ToolStreamPayload) error {
	ev := seam.StreamEvent{Sequence: *seq, EventType: eventType, MessageID: messageID, Delta: delta,
		ProviderItemID: itemID, ToolEvent: payload}
	if err := sink.Emit(ev); err != nil {
		return err
	}
	*seq++
	return nil
}

func nativeEvidence(status string) seam.Evidence {
	return seam.Evidence{Source: "codex.app-server", ProviderStatus: status, RedactionStatus: "redacted"}
}

func appendNativeContextCompactionEvidence(log *slog.Logger, session *seam.ProviderSession, msg InboundMessage, kind, itemID string, evidence *[]seam.Evidence) {
	if kind != itemTypeContextCompaction {
		return
	}
	threadID, turnID, observedAt := nativeThreadID(msg), nativeTurnID(msg), time.Now().UTC()
	// The Info receipt with the numbers is compactionFinished's.
	log.Debug("codex: native context compaction evidence recorded", "thread_id", threadID, "turn_id", turnID,
		"item_id", itemID, "active_thread_id", session.ProviderSessionID, "active_turn_id", session.ProviderTurnID,
		"observed_at", observedAt)
	*evidence = append(*evidence, nativeEvidence(fmt.Sprintf("context_compaction_completed thread_id=%s turn_id=%s item_id=%s observed_at=%s",
		threadID, turnID, itemID, observedAt.Format(time.RFC3339Nano))))
}

func logNativeObservation(log *slog.Logger, session *seam.ProviderSession, method, status, itemID, kind string,
	sequence int64, durationMS, exitCode *int64, projection string) {
	attrs := []any{"method", method, "thread_id", session.ProviderSessionID, "turn_id", session.ProviderTurnID,
		"item_id", itemID, "kind", kind, "sequence", sequence, "status", status, "projection", projection}
	if durationMS != nil {
		attrs = append(attrs, "duration_ms", *durationMS)
	}
	if exitCode != nil {
		attrs = append(attrs, "exit_code", *exitCode)
	}
	if projection == "complete" || projection == "complete_without_start" {
		log.Debug("codex: native tool observation", attrs...)
		return
	}
	log.Warn("codex: native tool observation requires attention", append(attrs, "effect", "native tool item not shown as a complete tool call")...)
}

func logNativeOutputDecision(log *slog.Logger, session *seam.ProviderSession, method, status, itemID string,
	sequence int64, outputState string, outputBytes int) {
	log.Debug("codex: native command output projection",
		"method", method, "thread_id", session.ProviderSessionID, "turn_id", session.ProviderTurnID,
		"item_id", itemID, "kind", itemTypeCommandExecution, "sequence", sequence,
		"status", status, "output_state", outputState, "output_bytes", outputBytes)
}

func isNativeObservation(method string) bool {
	return method == notifyItemStarted || method == notifyItemCompleted || method == notifyMCPToolProgress || method == notifyCommandOutputDelta
}

func isKnownNonToolItem(kind string) bool {
	switch kind {
	case "agentMessage", "reasoning", "userMessage", "contextCompaction", "hookPrompt",
		"plan", "subAgentActivity", "enteredReviewMode", "exitedReviewMode":
		return true
	default:
		return false
	}
}

func nativeNotificationIdentity(msg InboundMessage) (kind, itemID string) {
	var p struct {
		Item   json.RawMessage `json:"item"`
		ItemID string          `json:"itemId"`
	}
	if json.Unmarshal(msg.Params, &p) != nil {
		return "", p.ItemID
	}
	if len(p.Item) > 0 {
		kind, itemID, _ = nativeIdentity(p.Item)
	}
	return kind, firstNonEmptyNativeID(itemID, p.ItemID)
}

func nativeThreadID(msg InboundMessage) string {
	var p struct {
		ThreadID string `json:"threadId"`
	}
	_ = json.Unmarshal(msg.Params, &p)
	return p.ThreadID
}

func nativeTurnID(msg InboundMessage) string {
	var p struct {
		TurnID string `json:"turnId"`
	}
	_ = json.Unmarshal(msg.Params, &p)
	return p.TurnID
}

func firstNonEmptyNativeID(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
