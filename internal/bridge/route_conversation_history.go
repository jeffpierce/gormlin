package bridge

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func readConversationHistory(ctx context.Context, request seam.ConversationHistoryRequest, deps Deps) (seam.ConversationHistoryPage, error) {
	reader, ok := deps.Journal.(seam.ConversationHistoryReader)
	if !ok {
		return seam.ConversationHistoryPage{}, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Saved conversation history is unavailable."}
	}
	return reader.ReadConversationHistory(ctx, request)
}

func logConversationHistoryServed(log *slog.Logger, env Envelope, deps Deps, page seam.ConversationHistoryPage, payload any, queue, read time.Duration) {
	if !log.Enabled(context.Background(), slog.LevelInfo) {
		return
	}
	var request seam.ConversationHistoryRequest
	_ = json.Unmarshal(env.Payload, &request)
	log.Info("conversation history served", "module", string(seam.ModuleBridge), "receipt", true,
		"conversation_id", request.ConversationID, "endpoint_id", deps.Endpoint.EndpointID, "correlation_id", env.CorrelationID,
		"history_items", len(page.Items), "has_older", page.OlderCursor != "",
		"queue_ms", queue.Milliseconds(), "read_ms", read.Milliseconds(), "bytes", wireBytes(payload))
}

func logConversationHistoryRefused(log *slog.Logger, env Envelope, deps Deps, err error, queue, read time.Duration) {
	var request seam.ConversationHistoryRequest
	_ = json.Unmarshal(env.Payload, &request)
	log.Warn("conversation history refused", "module", string(seam.ModuleBridge), "receipt", true,
		"conversation_id", request.ConversationID, "endpoint_id", deps.Endpoint.EndpointID, "correlation_id", env.CorrelationID,
		"cause", typedCode(err, seam.CodeRouteUnavailable), "error", err.Error(),
		"queue_ms", queue.Milliseconds(), "read_ms", read.Milliseconds())
}
