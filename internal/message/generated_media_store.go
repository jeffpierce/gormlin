package message

import (
	"bytes"
	"context"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"log/slog"
	"strings"
	"unicode"
	"unicode/utf8"

	_ "golang.org/x/image/webp"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// GeneratedMediaWriter publishes model-produced image bytes. objects.Store
// implements it; the composition root passes the same store image input uses.
type GeneratedMediaWriter interface {
	Put(context.Context, []byte, string) (objects.Ref, error)
}

// generatedMediaStore is the host side of the model-output media contract
// (seam/generated_media.go) for one dispatch job. Every decision logs one
// receipt with the operation, attempt, route, model and provider item; never
// image bytes, the prompt, or a provider message body.
type generatedMediaStore struct {
	writer GeneratedMediaWriter
	log    *slog.Logger
	job    *dispatchJob
}

func (a *Authority) generatedMediaStore(job *dispatchJob) seam.ModelMediaStore {
	return &generatedMediaStore{writer: a.mediaObjects, log: a.logWith(job.op.operationID, job.op.traceID), job: job}
}

var generatedImageTypes = map[string]string{"png": "image/png", "jpeg": "image/jpeg", "gif": "image/gif", "webp": "image/webp"}

func (s *generatedMediaStore) StoreGeneratedImage(ctx context.Context, img seam.GeneratedImage) (seam.ContentBlock, error) {
	media := normalizeGeneratedMedia(img.Media)
	refuse := func(code, message string) (seam.ContentBlock, error) {
		s.log.Warn("message: generated image refused", s.attrs(media, img.ProviderItemID, "receipt", true,
			"effect", "the provider's image was rejected and is not stored",
			"decision_point", "generated_media_store", "code", code, "declared_media_type", boundedMediaType(img.MediaType),
			"bytes", len(img.Data))...)
		return seam.ContentBlock{}, &seam.GeneratedMediaError{Code: code, Message: message}
	}
	if s.writer == nil {
		return refuse("media_store_unavailable", "Gormlin has no object store for generated images in this session.")
	}
	if len(img.Data) == 0 {
		return refuse("empty_image", "The provider returned an empty image.")
	}
	if int64(len(img.Data)) > seam.MaxGeneratedImageBytes {
		return refuse("image_too_large", "The generated image is larger than Gormlin keeps (24 MiB).")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(img.Data))
	mediaType, known := generatedImageTypes[strings.ToLower(format)]
	if err != nil || !known || cfg.Width <= 0 || cfg.Height <= 0 {
		return refuse("not_an_image", "The provider's image bytes are not a PNG, JPEG, GIF or WebP image.")
	}
	if cfg.Width > 16384 || cfg.Height > 16384 {
		return refuse("image_dimensions", "The generated image's dimensions exceed what Gormlin shows (16384 pixels a side).")
	}
	if declared := boundedMediaType(img.MediaType); declared != "" && declared != mediaType {
		s.log.Info("message: generated image type corrected from its bytes", s.attrs(media, img.ProviderItemID,
			"decision_point", "generated_media_type", "declared_media_type", declared, "media_type", mediaType)...)
	}
	ref, err := s.writer.Put(ctx, img.Data, mediaType)
	if err != nil {
		var objectErr *objects.Error
		code := "unclassified"
		if errors.As(err, &objectErr) {
			code = objectErr.Code
		}
		s.log.Error("message: generated image object write failed", s.attrs(media, img.ProviderItemID, "receipt", true,
			"effect", "the generated image is not saved and the item is reported failed",
			"decision_point", "generated_media_store", "object_error", code, "bytes", len(img.Data))...)
		return seam.ContentBlock{}, &seam.GeneratedMediaError{Code: "object_store_failed", Message: "Gormlin could not save the generated image (" + code + ")."}
	}
	media.Width, media.Height = cfg.Width, cfg.Height
	block := seam.ContentBlock{Type: seam.ContentBlockImage, ProviderItemID: img.ProviderItemID, MediaType: mediaType,
		URI: (objects.Store{}).URI(ref), Size: ref.Size, Filename: "generated-" + ref.Digest[:12] + "." + extensionFor(mediaType), Generated: &media}
	s.log.Info("message: generated image stored", s.attrs(media, img.ProviderItemID, "receipt", true,
		"decision_point", "generated_media_store", "object_uri", block.URI, "bytes", ref.Size, "media_type", mediaType,
		"width", cfg.Width, "height", cfg.Height, "size", media.Size, "quality", media.Quality,
		"revised_prompt_bytes", len(media.RevisedPrompt))...)
	return block, nil
}

func (s *generatedMediaStore) FailedGeneratedImage(_ context.Context, itemID string, media seam.GeneratedMedia, code, message string) seam.ContentBlock {
	media = normalizeGeneratedMedia(media)
	code = boundedCode(code)
	media.Failure = &seam.GeneratedMediaFailure{Code: code, Message: boundedText(message, 400)}
	if media.Failure.Message == "" {
		media.Failure.Message = "The image was not generated."
	}
	s.log.Warn("message: generated image failed", s.attrs(media, itemID, "receipt", true,
		"effect", "no image was produced for this item",
		"decision_point", "generated_media_failure", "code", code)...)
	return seam.ContentBlock{Type: seam.ContentBlockImage, ProviderItemID: itemID, Generated: &media}
}

func (s *generatedMediaStore) attrs(media seam.GeneratedMedia, itemID string, extra ...any) []any {
	attempt := seam.OpaqueID("")
	if s.job != nil {
		attempt = s.job.currentUsageAttemptID
	}
	return append([]any{"attempt_id", attempt, "tool", media.Tool, "route_type_id", media.RouteTypeID,
		"account_id", media.AccountID, "model", media.Model, "generator", media.Generator, "provider_item_id", boundedText(itemID, 128)}, extra...)
}

// normalizeGeneratedMedia bounds every provider-reported field before it is
// kept as transcript provenance.
func normalizeGeneratedMedia(m seam.GeneratedMedia) seam.GeneratedMedia {
	m.Tool, m.Model, m.Generator = boundedText(m.Tool, 64), boundedText(m.Model, 128), boundedText(m.Generator, 128)
	m.AccountID, m.RouteTypeID = seam.OpaqueID(boundedText(string(m.AccountID), 128)), seam.OpaqueID(boundedText(string(m.RouteTypeID), 128))
	m.Size, m.Quality, m.Background = boundedText(m.Size, 32), boundedText(m.Quality, 32), boundedText(m.Background, 32)
	m.RevisedPrompt = boundedText(m.RevisedPrompt, seam.MaxGeneratedPromptBytes)
	m.Width, m.Height, m.Failure = 0, 0, nil
	return m
}

// boundedText drops control characters and cuts at a rune boundary.
func boundedText(value string, limit int) string {
	value = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, strings.TrimSpace(value))
	if len(value) <= limit {
		return value
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut]
}

func boundedCode(code string) string {
	code = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '.' || r == '-' {
			return r
		}
		if r >= 'A' && r <= 'Z' {
			return r + ('a' - 'A')
		}
		return '_'
	}, strings.TrimSpace(code))
	if code == "" {
		return "unreported"
	}
	return boundedText(code, 64)
}

func boundedMediaType(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if len(value) > 64 || strings.ContainsAny(value, " ;\r\n") {
		return ""
	}
	return value
}

func extensionFor(mediaType string) string {
	switch mediaType {
	case "image/jpeg":
		return "jpg"
	case "image/gif":
		return "gif"
	case "image/webp":
		return "webp"
	}
	return "png"
}
