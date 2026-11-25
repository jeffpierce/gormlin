package openai

import (
	"context"
	"log/slog"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxLoggedToolCallIDs = 16

// logChatToolImages is the per-request record of images on Chat Completions,
// written once the request is encoded: INFO for user attachments and for
// tool-result images sent as user image parts, WARN per cause for withheld ones.
// Counts, sizes and tool call ids only; image data is never logged.
func logChatToolImages(ctx context.Context, log *slog.Logger, req seam.DispatchRequest, r chatToolImageReport) {
	if log == nil {
		return
	}
	if r.userImages > 0 {
		log.InfoContext(ctx, "chat completions user images sent", "operation_id", req.Command.OperationID,
			"trace_id", req.Command.TraceID, "route", req.Binding.RouteTypeID, "route_instance_id", req.Binding.RouteInstanceID,
			"account_id", req.Binding.AccountID, "model", req.Binding.VendorModelID, "image_count", r.userImages,
			"bytes", r.userBytes, "source", "user_attachment", "delivery", "user_image_parts", "receipt", true)
	}
	if len(r.sent) > 0 {
		ids, bytes := imageCallIDs(r.sent)
		log.InfoContext(ctx, "chat completions tool-result images sent", append(toolImageAttrs(req, ids, len(r.sent), bytes),
			"delivery", "user_image_parts", "receipt", true)...)
	}
	causes := make([]string, 0, len(r.withheld))
	for cause := range r.withheld {
		causes = append(causes, cause)
	}
	sort.Strings(causes)
	for _, cause := range causes {
		images := r.withheld[cause]
		ids, bytes := imageCallIDs(images)
		log.WarnContext(ctx, "chat completions tool-result images withheld", append(toolImageAttrs(req, ids, len(images), bytes),
			"cause", cause, "delivery", "text_reference", "effect", "the model gets the image's text reference, not the image")...)
	}
}

// logToolResultImagesWithheld records a request whose tool-result images are
// not sent because of the bound model (model_no_vision, or an unreported
// vision fact on a route that requires one). The authority then projects them
// as text references; this is the line that says why. Silent when the request
// carries no tool-result image.
func logToolResultImagesWithheld(ctx context.Context, log *slog.Logger, req seam.DispatchRequest, cause string) {
	if log == nil {
		return
	}
	ids, count, bytes := requestToolResultImages(req)
	if count == 0 {
		return
	}
	log.InfoContext(ctx, "tool-result images not sent to this model", append(toolImageAttrs(req, ids, count, bytes),
		"cause", cause, "delivery", "text_reference", "input_modalities", inputModalitiesFact(req), "receipt", true,
		"effect", "the model gets each image's text reference, not the image")...)
}

func toolImageAttrs(req seam.DispatchRequest, ids []string, count int, bytes int64) []any {
	return []any{"operation_id", req.Command.OperationID, "trace_id", req.Command.TraceID,
		"route", req.Binding.RouteTypeID, "route_instance_id", req.Binding.RouteInstanceID,
		"account_id", req.Binding.AccountID, "model", req.Binding.VendorModelID,
		"tool_call_ids", boundIDs(ids), "tool_call_count", len(ids), "image_count", count, "bytes", bytes}
}

// imageCallIDs lists the distinct tool call ids in order and the total bytes.
func imageCallIDs(images []chatToolImage) ([]string, int64) {
	var ids []string
	var bytes int64
	seen := map[string]bool{}
	for _, image := range images {
		bytes += image.bytes
		if !seen[image.callID] {
			seen[image.callID] = true
			ids = append(ids, image.callID)
		}
	}
	return ids, bytes
}

func boundIDs(ids []string) []string {
	if len(ids) > maxLoggedToolCallIDs {
		return append(ids[:maxLoggedToolCallIDs:maxLoggedToolCallIDs], "more")
	}
	return ids
}

// requestToolResultImages counts the image blocks inside tool results across
// the request's history and current turns, before the authority hydrates them.
func requestToolResultImages(req seam.DispatchRequest) (ids []string, count int, bytes int64) {
	visit := func(content seam.Content) {
		for _, block := range content.Blocks {
			if block.Type != seam.ContentBlockToolResult || block.ToolResult == nil {
				continue
			}
			n := 0
			for _, inner := range block.ToolResult.Content.Blocks {
				if inner.Type == seam.ContentBlockImage {
					n++
					bytes += max(inner.Size, 0)
				}
			}
			if n > 0 {
				count += n
				ids = append(ids, string(block.ToolResult.ToolCallID))
			}
		}
	}
	working := func(sequence *seam.WorkingTurnSequence) {
		if sequence != nil {
			for _, turn := range sequence.Turns {
				visit(turn.Content)
			}
		}
	}
	for _, entry := range req.History.Entries {
		working(entry.WorkingTurns)
		visit(entry.Input)
		if entry.Response != nil {
			visit(*entry.Response)
		}
	}
	working(req.WorkingTurns)
	visit(req.Command.Input)
	return ids, count, bytes
}

// modelImageInputFact reads the bound model's retained input modalities: a
// reported list is known (with or without "image"); none reported is unknown.
func modelImageInputFact(req seam.DispatchRequest) (accepts, known bool) {
	if req.RouteModel == nil || req.RouteModel.Capabilities == nil || len(req.RouteModel.Capabilities.InputModalities) == 0 {
		return false, false
	}
	for _, modality := range req.RouteModel.Capabilities.InputModalities {
		if modality == "image" {
			return true, true
		}
	}
	return false, true
}

func inputModalitiesFact(req seam.DispatchRequest) string {
	switch accepts, known := modelImageInputFact(req); {
	case !known:
		return "not_reported"
	case accepts:
		return "includes_image"
	}
	return "text_only"
}
