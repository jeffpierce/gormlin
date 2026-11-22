package provider

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RecordGeneratedImage hands one decoded model-produced image to the
// dispatch's host store (seam/generated_media.go) and always returns the block
// to emit and keep: the stored image, or a named failure when it could not be
// kept. stored reports which. The host store logs the receipt either way.
func RecordGeneratedImage(ctx context.Context, store seam.ModelMediaStore, img seam.GeneratedImage) (block seam.ContentBlock, stored bool) {
	if store == nil {
		return FailedGeneratedImage(ctx, nil, img.ProviderItemID, img.Media, "media_store_unavailable",
			"This dispatch has no store for generated images."), false
	}
	block, err := store.StoreGeneratedImage(ctx, img)
	if err == nil {
		return block, true
	}
	code := "store_failed"
	var named *seam.GeneratedMediaError
	if errors.As(err, &named) {
		code = named.Code
	}
	return store.FailedGeneratedImage(ctx, img.ProviderItemID, img.Media, code, err.Error()), false
}

// FailedGeneratedImage records a provider-reported or local failure as a named
// transcript block. With no host store it builds the block itself.
func FailedGeneratedImage(ctx context.Context, store seam.ModelMediaStore, itemID string, media seam.GeneratedMedia, code, message string) seam.ContentBlock {
	if store != nil {
		return store.FailedGeneratedImage(ctx, itemID, media, code, message)
	}
	media.Failure = &seam.GeneratedMediaFailure{Code: code, Message: message}
	return seam.ContentBlock{Type: seam.ContentBlockImage, ProviderItemID: itemID, Generated: &media}
}

// DecodeGeneratedBase64 decodes a provider's base64 image payload (standard
// or URL alphabet, optionally a data: URL) within MaxGeneratedImageBytes.
func DecodeGeneratedBase64(value string) ([]byte, string, error) {
	declared := ""
	if strings.HasPrefix(value, "data:") {
		head, body, ok := strings.Cut(value, ",")
		if !ok || !strings.HasSuffix(head, ";base64") {
			return nil, "", errors.New("image data URL is not base64")
		}
		declared, value = strings.TrimSuffix(strings.TrimPrefix(head, "data:"), ";base64"), body
	}
	value = strings.TrimSpace(value)
	if int64(len(value)) > int64(base64.StdEncoding.EncodedLen(int(seam.MaxGeneratedImageBytes))) {
		return nil, declared, fmt.Errorf("image payload exceeds %d bytes", seam.MaxGeneratedImageBytes)
	}
	for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if data, err := encoding.DecodeString(value); err == nil {
			return data, declared, nil
		}
	}
	return nil, declared, errors.New("image payload is not valid base64")
}

// GeneratedImageDelta is the content.delta payload that shows one generated
// image (or its named failure) in the live transcript.
func GeneratedImageDelta(block seam.ContentBlock) *seam.Content {
	block.Data = nil
	return &seam.Content{Blocks: []seam.ContentBlock{block}}
}

// GeneratedMediaNote is what a route that cannot replay a model-produced image
// sends in its place, so the model still knows what it made earlier.
func GeneratedMediaNote(block seam.ContentBlock) string {
	g := block.Generated
	if g == nil {
		return "[Gormlin: an image appeared here earlier in this conversation; it is not re-sent in this request.]"
	}
	if g.Failure != nil {
		return fmt.Sprintf("[Gormlin: image generation failed here (%s): %s]", g.Failure.Code, g.Failure.Message)
	}
	parts := []string{}
	if block.MediaType != "" {
		parts = append(parts, block.MediaType)
	}
	if g.Width > 0 && g.Height > 0 {
		parts = append(parts, fmt.Sprintf("%dx%d", g.Width, g.Height))
	}
	if g.Generator != "" {
		parts = append(parts, seam.GeneratorDisplay(g.Generator))
	} else if g.Model != "" {
		parts = append(parts, g.Model)
	}
	note := "[Gormlin: an image generated earlier in this conversation is shown to the user here"
	if len(parts) > 0 {
		note += " (" + strings.Join(parts, ", ") + ")"
	}
	note += ". It is not re-sent in this request."
	if prompt := clip(g.RevisedPrompt, 600); prompt != "" {
		note += " Prompt it was drawn from: " + fmt.Sprintf("%q", prompt)
	}
	return note + "]"
}

func clip(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut] + "…"
}
