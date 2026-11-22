package codex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// codexImageItem is the app-server protocol v2 ImageGenerationItem. Since
// openai/codex aabf13307a (2026-10-15, "Store generated image items as
// attachment references", #54398) the image is an untagged GeneratedImageRef
// flattened into the item: {fileId} when Codex uploaded it to its attachment
// store, else {result} (inline base64). savedPath is still sent when Codex
// wrote the image to disk; with the OmitAppServerNotificationMedia feature
// result arrives empty even though the image exists. Older Codex sends result.
type codexImageItem struct {
	Status        string          `json:"status"`
	Result        string          `json:"result"`
	FileID        string          `json:"fileId"`
	SavedPath     string          `json:"savedPath"`
	RevisedPrompt *string         `json:"revisedPrompt"`
	Failure       json.RawMessage `json:"failure"`
}

// recordImageGeneration keeps the image a completed Codex imageGeneration
// thread item reports. The native tool row already shows the action; this
// stores the image through the host's model-output media store
// (seam/generated_media.go), so its bytes are sniffed and bounded like every
// other generated image, and emits it on content.delta right after that row.
// The bytes come from the inline result, else from savedPath on disk. A
// failed item is the named failure block; an item that names an image Gormlin
// cannot read says so with the path and file id, never that no image was
// made. Codex owns its own thread history, so nothing is replayed back to it.
func (e turnEmitter) recordImageGeneration(raw json.RawMessage, itemID string) error {
	block, err := e.projectImageGeneration(raw, itemID)
	if err != nil {
		return err
	}
	id := itemID
	return e.a.emit(e.sink, e.seq, e.messageID, seam.StreamContentDelta, provider.GeneratedImageDelta(block), &id, false, nil)
}

// Both live output and recovery retain the same media block and failure shape.
func (e turnEmitter) projectImageGeneration(raw json.RawMessage, itemID string) (seam.ContentBlock, error) {
	var item codexImageItem
	if err := json.Unmarshal(raw, &item); err != nil {
		e.log.Warn("codex: image generation item unreadable", e.coordinates("item_id", itemID,
			"decision_point", "generated_image", "codex_version", e.codexVersion, "cause", err.Error(), "effect", "generated image not shown")...)
		return seam.ContentBlock{}, err
	}
	media := seam.GeneratedMedia{Tool: seam.GeneratedToolCodexImageGeneration, RouteTypeID: e.binding.RouteTypeID,
		AccountID: e.binding.AccountID, Model: e.binding.VendorModelID,
		// Codex picks the image model upstream and the item does not report it:
		// say so instead of leaving Generator empty, which reads as "the chat
		// model drew it".
		Generator: seam.GeneratorCodexNativeUnreported}
	if item.RevisedPrompt != nil {
		media.RevisedPrompt = *item.RevisedPrompt
	}
	variant, readCause := imageVariant(item), ""
	var block seam.ContentBlock
	failure := bytes.TrimSpace(item.Failure)
	switch {
	case len(failure) > 0 && !bytes.Equal(failure, []byte("null")):
		code, message := codexImageFailure(failure)
		block = provider.FailedGeneratedImage(e.ctx, e.media, itemID, media, code, message)
	case variant == "inline":
		data, declared, err := provider.DecodeGeneratedBase64(item.Result)
		if err != nil {
			block = provider.FailedGeneratedImage(e.ctx, e.media, itemID, media, "invalid_image_payload",
				"Codex's image payload could not be decoded.")
			break
		}
		block, _ = provider.RecordGeneratedImage(e.ctx, e.media, seam.GeneratedImage{Data: data, MediaType: declared,
			ProviderItemID: itemID, Media: media})
	case variant == "saved_path":
		var data []byte
		if data, readCause = readSavedImage(item.SavedPath); readCause == "" {
			block, _ = provider.RecordGeneratedImage(e.ctx, e.media, seam.GeneratedImage{Data: data,
				ProviderItemID: itemID, Media: media})
			break
		}
		block = provider.FailedGeneratedImage(e.ctx, e.media, itemID, media, "codex_image_file_reference_unreadable",
			unreadableImageMessage(item, readCause))
	case variant == "file_id":
		block = provider.FailedGeneratedImage(e.ctx, e.media, itemID, media, "codex_image_file_reference_unreadable",
			unreadableImageMessage(item, "no_inline_result_or_saved_path"))
	default:
		block = provider.FailedGeneratedImage(e.ctx, e.media, itemID, media, "no_image_returned",
			"Codex finished the image generation without an image (status "+item.Status+").")
	}
	outcome := "stored"
	if block.Generated != nil && block.Generated.Failure != nil {
		outcome = "failed:" + block.Generated.Failure.Code
	}
	attrs := e.coordinates("item_id", itemID, "decision_point", "generated_image", "codex_version", e.codexVersion,
		"status", item.Status, "generator", media.Generator, "image_model_reported", false, "chat_model", media.Model, "image_variant", variant, "file_id", boundedFileID(item.FileID),
		"saved_path", item.SavedPath, "outcome", outcome, "object_uri", block.URI, "bytes", block.Size)
	if readCause != "" {
		e.log.Warn("codex: image generation file unreadable", append(attrs, "read_cause", readCause, "effect", "image shown as a failed block")...)
	} else {
		e.log.Info("codex: image generation item recorded", attrs...)
	}
	return block, nil
}

// imageVariant names which image representation arrived: inline (result),
// saved_path (a file on disk), file_id (an attachment reference only), or none.
func imageVariant(item codexImageItem) string {
	switch {
	case item.Result != "":
		return "inline"
	case item.SavedPath != "":
		return "saved_path"
	case item.FileID != "":
		return "file_id"
	}
	return "none"
}

// unreadableImageMessage is the transcript sentence when Codex reported an
// image Gormlin could not read: it names the file and the attachment id.
func unreadableImageMessage(item codexImageItem, cause string) string {
	message := "Codex reported a generated image, but Gormlin could not read it"
	if item.SavedPath != "" {
		message += fmt.Sprintf(" from %s", item.SavedPath)
	}
	if id := boundedFileID(item.FileID); id != "" {
		message += fmt.Sprintf(" (Codex attachment %s)", id)
	}
	return message + " (" + cause + ")."
}

// codexImageFailure names the protocol's ImageGenerationFailure variants.
func codexImageFailure(raw json.RawMessage) (string, string) {
	var failure struct {
		Type     string `json:"type"`
		LimitID  string `json:"limitId"`
		ResetsAt *int64 `json:"resetsAt"`
	}
	if json.Unmarshal(raw, &failure) != nil || failure.Type == "" {
		return "codex_image_failed", "Codex reported that image generation failed."
	}
	if failure.Type == "usageLimitExceeded" {
		message := "Codex's image generation usage limit is reached"
		if failure.ResetsAt != nil && *failure.ResetsAt > 0 {
			message += fmt.Sprintf("; it resets at %s", time.Unix(*failure.ResetsAt, 0).UTC().Format(time.RFC3339))
		}
		return "usage_limit_exceeded", message + "."
	}
	return "codex_" + failure.Type, "Codex reported that image generation failed (" + failure.Type + ")."
}
