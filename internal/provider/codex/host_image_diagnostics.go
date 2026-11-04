package codex

import "log/slog"

func countDynamicReplyImages(reply dynamicToolResponse) int {
	count := 0
	for _, item := range reply.ContentItems {
		if item.Type == "inputImage" {
			count++
		}
	}
	return count
}

func logHostImageReply(log *slog.Logger, callID, tool string, canonicalCount int, canonicalBytes int64, preparedPayloads, nativeItems int, hydrationAvailable, sizeLimited bool) {
	disposition := "attached"
	switch {
	case sizeLimited:
		disposition = "size_limited"
	case nativeItems == 0:
		disposition = "unavailable"
	case nativeItems < canonicalCount:
		disposition = "partial"
	}
	fields := []any{"receipt", true, "call_id", callID, "tool", tool,
		"canonical_image_count", canonicalCount, "canonical_image_bytes", canonicalBytes,
		"transient_payload_count", preparedPayloads, "native_image_item_count", nativeItems,
		"hydration_hook_available", hydrationAvailable, "image_reply_disposition", disposition}
	if disposition == "unavailable" || disposition == "partial" || disposition == "size_limited" {
		log.Warn("codex: host tool image reply prepared", append(fields, "effect", "agent receives fewer or no images than the tool returned")...)
		return
	}
	log.Info("codex: host tool image reply prepared", fields...)
}
