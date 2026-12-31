package gemini

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/gif"
	"image/png"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Size limits. Google documents inline data up to 100 MB per request, 50 MB
// for PDFs (RV-08c, Gemini file input methods, observed 2026-09-10); an object
// over that is refused as larger than the provider accepts. maxRequestBytes is
// Gormlin's own bound on the encoded body: it covers the shared hydrator's
// whole-dispatch cap (objects.MaxSize raw, about 42.7 MiB once base64-encoded)
// with about 21 MiB left for text, and stays under Google's 100 MB.
const (
	maxRequestBytes      = 64 << 20
	geminiInlineLimit    = 100_000_000
	geminiPDFInlineLimit = 50_000_000
)

func providerInlineLimit(mediaType string) int {
	if mediaType == "application/pdf" {
		return geminiPDFInlineLimit
	}
	return geminiInlineLimit
}

// sizeRefusal names which limit an object crosses: Gormlin's own request bound
// (its own code and sentence) or Google's documented inline limit. decoded is
// zero before decoding, when only the encoded length is known.
func sizeRefusal(mediaType string, encoded, decoded int) *mediaRefusal {
	if encoded > maxRequestBytes {
		return &mediaRefusal{"image_over_request_bound", fmt.Sprintf("attachment is %d bytes base64-encoded, over Gormlin's own %d byte Gemini request bound", encoded, maxRequestBytes)}
	}
	if limit := providerInlineLimit(mediaType); decoded > limit {
		return &mediaRefusal{"image_too_large", fmt.Sprintf("attachment is %d bytes, over Gemini's documented %d byte inline limit for %s", decoded, limit, mediaType)}
	}
	return nil
}

// nativeFileTypes are the media types a user file attachment is sent as on
// this route, as an inlineData part: PDF (the same form as SupportsPDFInput),
// Google's documented video input types
// (ai.google.dev/gemini-api/docs/video-understanding, read 2026-12-31), its
// documented audio input types, and the still images the image path already
// sends. GIF is listed because the encoder sends its first frame in PNG: it is
// converted, never dropped. Text and code are absent on purpose: valid UTF-8
// text stays the message authority's named inline text form, so nothing claims
// it as a file.
var nativeFileTypes = map[string]bool{
	"application/pdf": true,
	"image/png":       true, "image/jpeg": true, "image/webp": true, "image/heic": true, "image/heif": true,
	"image/gif": true,
	"audio/wav": true, "audio/x-wav": true, "audio/mp3": true, "audio/mpeg": true, "audio/aiff": true,
	"audio/aac": true, "audio/ogg": true, "audio/flac": true,
	"video/mp4": true, "video/mpeg": true, "video/mov": true, "video/avi": true, "video/x-flv": true,
	"video/mpg": true, "video/webm": true, "video/wmv": true, "video/3gpp": true,
}

// inlineTypes are every media type the wire accepts as inlineData: the native
// file types above plus the text documents a tool result may carry. A user's
// text file does not come here; the message authority sends it as inline text.
// GIF needs no separate entry: inlineBlob handles it before this check.
var inlineTypes = func() map[string]bool {
	types := map[string]bool{
		"text/plain": true, "text/markdown": true, "text/csv": true, "text/html": true,
		"text/xml": true, "application/json": true,
	}
	for mediaType := range nativeFileTypes {
		types[mediaType] = true
	}
	return types
}()

// SupportsFileInputFor reports whether this adapter carries b natively, so the
// message authority can decide per file between inlineData and delivery by a
// local file the model reads through tools. The answer uses metadata only (the
// block kind, its declared media type and its size) and never reads bytes:
// true means inlineBlob will emit an inlineData part for exactly this block,
// false means the encoder would withhold it. Text is not claimed here, and
// images keep the image path's own preparation; a document block carrying an
// image type is still carried natively. Explicit text-only bindings decline audio and video.
func (a *Adapter) SupportsFileInputFor(req seam.DispatchRequest, b seam.ContentBlock) bool {
	if req.RouteModel != nil && req.RouteModel.Capabilities != nil {
		modalities := req.RouteModel.Capabilities.InputModalities
		if len(modalities) == 1 && strings.EqualFold(strings.TrimSpace(modalities[0]), "text") && (strings.HasPrefix(b.MediaType, "audio/") || strings.HasPrefix(b.MediaType, "video/")) {
			if a != nil && a.log != nil {
				a.log.Info("gemini file input choice", "native", false, "reason", "model_text_only", "media_type", b.MediaType)
			}
			return false
		}
	}
	switch b.Type {
	case seam.ContentBlockDocument, seam.ContentBlockAudio, seam.ContentBlockImage:
		return nativeFileFits(b.MediaType, b.Size)
	default:
		return false
	}
}

// nativeFileFits answers, from metadata, the question inlineBlob answers after
// reading the bytes: is this type one the encoder emits, and does its size fit
// both Google's documented inline limit for it and Gormlin's own encoded
// request bound? The same sizeRefusal is used, so the two checks cannot drift.
func nativeFileFits(mediaType string, size int64) bool {
	mediaType = geminiMediaType(mediaType)
	if !nativeFileTypes[mediaType] || size <= 0 || size > maxRequestBytes {
		return false
	}
	return sizeRefusal(mediaType, base64.StdEncoding.EncodedLen(int(size)), int(size)) == nil
}

// Google uses these video MIME spellings in its inline input API.
func geminiMediaType(mediaType string) string {
	switch mediaType {
	case "video/quicktime":
		return "video/mov"
	case "video/x-msvideo":
		return "video/avi"
	case "video/x-ms-wmv":
		return "video/wmv"
	default:
		return mediaType
	}
}

type wireBlob struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}

// mediaRefusal says why a block could not become inlineData. Reason is a
// closed refusal code; detail is Gormlin-authored (types, sizes).
type mediaRefusal struct{ reason, detail string }

// inlineBlob turns a block the host hydrated for this dispatch into a Gemini
// blob. Only the transient dispatch copy carries bytes; canonical content keeps
// its object reference.
func inlineBlob(block seam.ContentBlock) (wireBlob, int, bool, *mediaRefusal) {
	mediaType := geminiMediaType(block.MediaType)
	if mediaType != "image/gif" && !inlineTypes[mediaType] {
		return wireBlob{}, 0, false, &mediaRefusal{"image_type_unsupported", "media type " + strconv.Quote(mediaType) + " is not accepted by Gemini"}
	}
	var payload struct {
		Encoding string `json:"encoding"`
		Data     string `json:"data"`
	}
	if len(block.Data) == 0 || json.Unmarshal(block.Data, &payload) != nil || payload.Encoding != "base64" || payload.Data == "" {
		return wireBlob{}, 0, false, &mediaRefusal{"image_data_invalid", "attachment has no hydrated bytes"}
	}
	if refusal := sizeRefusal(mediaType, len(payload.Data), 0); refusal != nil {
		return wireBlob{}, 0, false, refusal
	}
	decoded, err := base64.StdEncoding.Strict().DecodeString(payload.Data)
	if err != nil || len(decoded) == 0 {
		return wireBlob{}, 0, false, &mediaRefusal{"image_data_invalid", "hydrated attachment base64 does not decode"}
	}
	if block.Size > 0 && int64(len(decoded)) != block.Size {
		return wireBlob{}, 0, false, &mediaRefusal{"image_data_invalid", fmt.Sprintf("decoded size %d does not match declared size %d", len(decoded), block.Size)}
	}
	if refusal := sizeRefusal(mediaType, len(payload.Data), len(decoded)); refusal != nil {
		return wireBlob{}, 0, false, refusal
	}
	if mediaType != "image/gif" {
		return wireBlob{MimeType: mediaType, Data: payload.Data}, len(decoded), false, nil
	}
	converted, err := gifFirstFramePNG(decoded)
	if err != nil {
		return wireBlob{}, 0, false, &mediaRefusal{"image_data_invalid", "GIF could not be converted to PNG: " + err.Error()}
	}
	if refusal := sizeRefusal("image/png", base64.StdEncoding.EncodedLen(len(converted)), len(converted)); refusal != nil {
		refusal.detail = "first frame converted from GIF: " + refusal.detail
		return wireBlob{}, 0, false, refusal
	}
	return wireBlob{MimeType: "image/png", Data: base64.StdEncoding.EncodeToString(converted)}, len(converted), true, nil
}

// gifFirstFramePNG re-encodes a GIF's first frame as PNG. Dimensions are
// checked before decoding so a hostile header cannot force a huge allocation.
func gifFirstFramePNG(data []byte) ([]byte, error) {
	config, err := gif.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("invalid GIF header")
	}
	if config.Width <= 0 || config.Height <= 0 || config.Width*config.Height > 40_000_000 {
		return nil, fmt.Errorf("GIF is %dx%d, over the conversion bound", config.Width, config.Height)
	}
	frame, err := gif.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("invalid GIF frame")
	}
	var out bytes.Buffer
	if err := png.Encode(&out, frame); err != nil {
		return nil, fmt.Errorf("PNG encoding failed")
	}
	return out.Bytes(), nil
}

// mediaParts returns the caption and inlineData parts for one hydrated block,
// recording what was sent (or withheld) on the plan. current marks the turn
// being sent now: a defect there is refused by name, while an old attachment
// in history becomes a text placeholder so it cannot lock the conversation.
func (b *requestBuilder) mediaParts(where string, block seam.ContentBlock, current bool) ([]wirePart, string, error) {
	blob, size, converted, refusal := inlineBlob(block)
	if refusal != nil {
		if current && where == "user" && block.Type == seam.ContentBlockImage {
			return nil, "", refuseDetail(refusal.reason, refusal.detail)
		}
		b.plan.media.withhold(where, block, withheldReason[refusal.reason])
		return nil, "", nil
	}
	if converted {
		b.plan.media.gifConverted++
	}
	b.plan.media.sent(where, size)
	caption := fmt.Sprintf("[%s attachment follows as inline media: media type %s; %d bytes", block.Type, blob.MimeType, size)
	if block.Filename != "" {
		caption += "; filename " + block.Filename
	}
	if converted {
		caption += "; converted from GIF, first frame only"
	}
	caption += "]"
	return []wirePart{{Text: caption, textPresent: true}, {InlineData: mustRaw(blob)}}, caption, nil
}

func mustRaw(blob wireBlob) json.RawMessage {
	raw, _ := json.Marshal(blob)
	return raw
}

// withheldReason words a media refusal for the "gemini media withheld" log
// line, where the block may be any media kind, not only an image.
var withheldReason = map[string]string{
	"image_type_unsupported":   "media_type_not_accepted_by_gemini",
	"image_too_large":          "over_gemini_inline_limit",
	"image_over_request_bound": "over_gormlin_request_bound",
	"image_data_invalid":       "hydrated_bytes_invalid",
}

// mediaStats is what the prepared-request log line reports about inline media.
type mediaStats struct {
	userParts, toolParts int
	bytes                int64
	gifConverted         int
	withheld             []withheldMedia
}

type withheldMedia struct {
	where, kind, mediaType, reason string
	size                           int64
}

func (m *mediaStats) sent(where string, size int) {
	if where == "tool_result" {
		m.toolParts++
	} else {
		m.userParts++
	}
	m.bytes += int64(size)
}

func (m *mediaStats) withhold(where string, block seam.ContentBlock, reason string) {
	if len(m.withheld) < 64 {
		m.withheld = append(m.withheld, withheldMedia{where: where, kind: string(block.Type), mediaType: block.MediaType, reason: reason, size: block.Size})
	}
}
