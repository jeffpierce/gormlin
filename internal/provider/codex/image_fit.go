package codex

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	_ "golang.org/x/image/webp"

	xdraw "golang.org/x/image/draw"
)

// Codex receives images base64-encoded inside one JSON-RPC frame. Rather than
// refusing a request that outgrows the frame, the largest images are shrunk
// step by step. 2048px is the largest side the model reads at high detail,
// so the first step loses nothing the model would have seen.
var imageFitSides = []int{2048, 1536, 1024, 768, 512}

const frameMarginBytes = 64 << 10

// maxShrinkPixels bounds what Gormlin will decode to shrink. Images arrive
// from host and MCP tools (untrusted), and a small PNG can declare enormous
// dimensions; anything larger is treated as not shrinkable.
const maxShrinkPixels = 40_000_000

type fitState struct {
	step int
	done bool
}

// fitImageInputs returns the (possibly re-encoded) images, how many were
// re-encoded, and the estimated request bytes. textBytes is the JSON-escaped
// size of the text input. It stops between steps once ctx is done, so Stop
// never waits for the whole decode/scale/encode loop.
func fitImageInputs(ctx context.Context, textBytes int, images []appserver.UserInput, frameBytes int) ([]appserver.UserInput, int, int, error) {
	total := func() int {
		n := textBytes + frameMarginBytes
		for _, input := range images {
			n += len(input.URL) + 32
		}
		return n
	}
	if total() <= frameBytes {
		return images, 0, total(), nil
	}
	original, largest := total(), 0
	for _, input := range images {
		if len(input.URL) > largest {
			largest = len(input.URL)
		}
	}
	images = append([]appserver.UserInput(nil), images...)
	states := make([]fitState, len(images))
	reencoded, unshrinkable := map[int]bool{}, 0
	for total() > frameBytes {
		if err := ctx.Err(); err != nil {
			return nil, len(reencoded), total(), err
		}
		index := -1
		for i, input := range images {
			if !states[i].done && (index < 0 || len(input.URL) > len(images[index].URL)) {
				index = i
			}
		}
		if index < 0 {
			break
		}
		state := &states[index]
		if state.step >= len(imageFitSides) {
			state.done = true
			continue
		}
		smaller, err := shrinkDataURL(images[index].URL, imageFitSides[state.step])
		state.step++
		if err != nil {
			state.done = true
			unshrinkable++
			continue
		}
		if len(smaller) < len(images[index].URL) {
			images[index].URL = smaller
			reencoded[index] = true
		}
	}
	if total() > frameBytes {
		detail := fmt.Sprintf("request is %s of text; the Codex transport frame is %s", megabytes(total()), megabytes(frameBytes))
		if len(images) > 0 {
			detail = fmt.Sprintf("request is %s (largest image %s) and stays %s after shrinking %d of %d image(s) (%d could not be decoded or shrunk); the Codex transport frame is %s",
				megabytes(original), megabytes(largest), megabytes(total()), len(reencoded), len(images), unshrinkable, megabytes(frameBytes))
		}
		return nil, len(reencoded), total(), &provider.RequestRefusal{Provider: "codex", Reason: "request_size_exceeded", Detail: detail}
	}
	return images, len(reencoded), total(), nil
}

func megabytes(n int) string { return fmt.Sprintf("%.1f MB", float64(n)/(1<<20)) }

// shrinkDataURL decodes one data URL, scales it to fit maxSide, and encodes
// JPEG (opaque) or PNG (with transparency).
func shrinkDataURL(url string, maxSide int) (string, error) {
	comma := strings.IndexByte(url, ',')
	if !strings.HasPrefix(url, "data:") || comma < 0 || !strings.HasSuffix(url[:comma], ";base64") {
		return "", fmt.Errorf("codex image fit: not a base64 data URL")
	}
	raw, err := base64.StdEncoding.DecodeString(url[comma+1:])
	if err != nil {
		return "", fmt.Errorf("codex image fit: base64: %w", err)
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return "", fmt.Errorf("codex image fit: decode header: %w", err)
	}
	if config.Width <= 0 || config.Height <= 0 || int64(config.Width)*int64(config.Height) > maxShrinkPixels {
		return "", fmt.Errorf("codex image fit: %dx%d exceeds the %d-pixel shrink bound", config.Width, config.Height, maxShrinkPixels)
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return "", fmt.Errorf("codex image fit: decode: %w", err)
	}
	bounds := src.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return "", fmt.Errorf("codex image fit: empty image")
	}
	if w > maxSide || h > maxSide {
		if w >= h {
			w, h = maxSide, max(1, h*maxSide/bounds.Dx())
		} else {
			w, h = max(1, w*maxSide/bounds.Dy()), maxSide
		}
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, bounds, xdraw.Src, nil)
		src = dst
	}
	var out bytes.Buffer
	mediaType := "image/jpeg"
	if opaque, ok := src.(interface{ Opaque() bool }); ok && !opaque.Opaque() {
		mediaType = "image/png"
		err = (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&out, src)
	} else {
		err = jpeg.Encode(&out, src, &jpeg.Options{Quality: 85})
	}
	if err != nil {
		return "", fmt.Errorf("codex image fit: encode: %w", err)
	}
	return "data:" + mediaType + ";base64," + base64.StdEncoding.EncodeToString(out.Bytes()), nil
}
