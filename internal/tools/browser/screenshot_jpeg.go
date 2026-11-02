package browser

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
)

// screenshotJPEGQuality is the quality DESIGN.md names for browser::screenshot.
const screenshotJPEGQuality = 75

// screenshotJPEG re-encodes the captured PNG as the JPEG the model is sent.
func screenshotJPEG(png []byte) ([]byte, error) {
	img, _, err := image.Decode(bytes.NewReader(png))
	if err != nil {
		return nil, fmt.Errorf("decode captured PNG: %w", err)
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: screenshotJPEGQuality}); err != nil {
		return nil, fmt.Errorf("encode JPEG: %w", err)
	}
	return out.Bytes(), nil
}
