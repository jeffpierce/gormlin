package gemini

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/gif"
	"image/png"
	"strconv"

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

// inlineTypes are the media types Gemini accepts as inlineData. GIF is not
// among them, so a GIF is sent as its first frame in PNG.
var inlineTypes = map[string]bool{
	"image/png": true, "image/jpeg": true, "image/webp": true, "image/heic": true, "image/heif": true,
	"application/pdf": true, "text/plain": true, "text/markdown": true, "text/csv": true, "text/html": true,
	"text/xml": true, "application/json": true,
	"audio/wav": true, "audio/x-wav": true, "audio/mp3": true, "audio/mpeg": true, "audio/aiff": true,
	"audio/aac": true, "audio/ogg": true, "audio/flac": true,
}

type wireBlob struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}

// mediaRefusal says why a block could not become inlineData. Reason is a
// closed refusal code; detail is Gormlin-authored (types, sizes).
type mediaRefusal struct{ reason, detail string }

func (r *mediaRefusal) Error() string { return r.reason + ": " + r.detail }

// inlineBlob turns a block the host hydrated for this dispatch into a Gemini
// blob. Only the transient dispatch copy carries bytes; canonical content keeps
// its object reference.
func inlineBlob(block seam.ContentBlock) (wireBlob, int, bool, *mediaRefusal) {
	mediaType := block.MediaType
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
