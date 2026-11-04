package codex

import (
	"context"
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
)

// maxDynamicReplyBytes is the native reply size Codex accepts for one host
// tool result.
const maxDynamicReplyBytes = 4 << 20

// fitHostReply shrinks the images in a host tool reply (Retina screenshots are
// the usual cause) until the reply fits, instead of withholding the whole
// result from the model. Text items are never changed.
func fitHostReply(ctx context.Context, log *slog.Logger, callID, tool string, reply dynamicToolResponse) dynamicToolResponse {
	textBytes, images, positions := 256, []appserver.UserInput{}, []int{}
	for i, item := range reply.ContentItems {
		if item.Type == "inputImage" {
			images = append(images, appserver.UserInput{Type: "image", URL: item.ImageURL})
			positions = append(positions, i)
			continue
		}
		if item.Text != nil {
			textBytes += len(*item.Text) + 64
		}
	}
	fitted, ok := fitReplyImages(ctx, log, "dynamic", callID, tool, textBytes, images)
	if !ok {
		return reply
	}
	out := dynamicToolResponse{Success: reply.Success, ContentItems: append([]dynamicToolContent(nil), reply.ContentItems...)}
	for i, position := range positions {
		out.ContentItems[position].ImageURL = fitted[i].URL
	}
	return out
}

// fitMCPImages balances the images of one MCP host reply against the native
// reply limit (largest first, step by step), so one screenshot cannot starve
// the others. It reports false when the reply still cannot fit.
func fitMCPImages(ctx context.Context, log *slog.Logger, callID, tool string, result *hostMCPToolResult, encodedBytes int) bool {
	images, positions, imageBytes := []appserver.UserInput{}, []int{}, 0
	for i, item := range result.Content {
		if item.Type != "image" || item.Data == nil || item.MimeType == nil {
			continue
		}
		images = append(images, appserver.UserInput{Type: "image", URL: "data:" + *item.MimeType + ";base64," + *item.Data})
		positions = append(positions, i)
		imageBytes += len(*item.Data)
	}
	if len(images) == 0 {
		return encodedBytes <= maxHostMCPReplyBytes
	}
	fitted, ok := fitReplyImages(ctx, log, "mcp", callID, tool, encodedBytes-imageBytes, images)
	if !ok {
		return encodedBytes <= maxHostMCPReplyBytes
	}
	for i, position := range positions {
		media, data, found := strings.Cut(strings.TrimPrefix(fitted[i].URL, "data:"), ";base64,")
		if !found {
			return false
		}
		result.Content[position].Data, result.Content[position].MimeType = &data, &media
	}
	return true
}

// fitReplyImages runs the shared shrink against the 4 MB native reply limit
// and records the decision. ok=false means "leave the reply as it was".
func fitReplyImages(ctx context.Context, log *slog.Logger, kind, callID, tool string, textBytes int,
	images []appserver.UserInput) ([]appserver.UserInput, bool) {
	if len(images) == 0 {
		return nil, false
	}
	before := textBytes
	for _, image := range images {
		before += len(image.URL)
	}
	fitted, reencoded, after, err := fitImageInputs(ctx, textBytes, images, maxDynamicReplyBytes)
	if reencoded == 0 && err == nil {
		return nil, false
	}
	attrs := []any{"receipt", true, "reply_kind", kind, "call_id", callID, "tool", tool, "images", len(images),
		"images_reencoded", reencoded, "reply_bytes_before", before, "reply_bytes_after", after, "max_reply_bytes", maxDynamicReplyBytes}
	if err != nil {
		log.Warn("codex: host tool images could not be shrunk to the native reply limit", append(attrs, "cause", err.Error(), "effect", "images omitted from the tool reply")...)
		return nil, false
	}
	log.Info("codex: host tool images shrunk to fit the native reply limit", attrs...)
	return fitted, true
}
