package provider

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// An earlier generated image over a provider's per-image limit is downscaled
// with its aspect ratio kept, not dropped; missing bytes are named.
func TestGeneratedImageBytesDownscalesOverLimit(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 2400, 1600))
	rng := rand.New(rand.NewSource(1))
	for i := range src.Pix {
		src.Pix[i] = uint8(rng.Intn(256))
	}
	src.Set(0, 0, color.NRGBA{A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	limit := 7_500_000
	if buf.Len() <= limit {
		t.Fatalf("fixture is %d bytes, not over the limit", buf.Len())
	}
	hydrated, _ := json.Marshal(map[string]string{"encoding": "base64", "data": base64.StdEncoding.EncodeToString(buf.Bytes())})
	block := seam.ContentBlock{Type: seam.ContentBlockImage, MediaType: "image/png", URI: "x", Data: hydrated, Generated: &seam.GeneratedMedia{Model: "m"}}
	data, mediaType, reason, ok := GeneratedImageBytes(block, limit)
	if !ok || reason != ReplayTooLargeDownscaled {
		t.Fatalf("ok=%v reason=%q", ok, reason)
	}
	decoded, _ := base64.StdEncoding.DecodeString(data)
	cfg, _, err := image.DecodeConfig(bytes.NewReader(decoded))
	if err != nil || len(decoded) > limit || cfg.Width != 2048 || cfg.Height != 1365 || mediaType == "" {
		t.Fatalf("downscaled %dx%d %s %d bytes err=%v", cfg.Width, cfg.Height, mediaType, len(decoded), err)
	}
	block.Data = nil
	if _, _, reason, ok := GeneratedImageBytes(block, limit); ok || reason != ReplayBytesMissing {
		t.Fatalf("missing bytes: ok=%v reason=%q", ok, reason)
	}
}
