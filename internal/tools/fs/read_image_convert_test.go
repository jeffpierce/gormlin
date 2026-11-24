package fs

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/image/tiff"
)

// Every format an image viewer opens comes out as something a provider takes.
func TestPrepareImageConvertsWhatProvidersRefuse(t *testing.T) {
	big := image.NewRGBA(image.Rect(0, 0, 9000, 300)) // wider than providers take
	for x := 0; x < 9000; x++ {
		big.Set(x, x%300, color.RGBA{R: uint8(x), G: 90, B: 200, A: 255})
	}
	var bigPNG, tif bytes.Buffer
	if err := png.Encode(&bigPNG, big); err != nil {
		t.Fatal(err)
	}
	if err := tiff.Encode(&tif, big.SubImage(image.Rect(0, 0, 400, 300)), nil); err != nil {
		t.Fatal(err)
	}
	cases := map[string][]byte{"oversized png": bigPNG.Bytes(), "tiff": tif.Bytes()}
	// Real files (BMP, ICO, AVIF, HEIC, a photo) when a sample folder is named.
	if dir := os.Getenv("GORMLIN_IMAGE_SAMPLES"); dir != "" {
		files, _ := filepath.Glob(filepath.Join(dir, "*"))
		for _, f := range files {
			data, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			cases[filepath.Base(f)] = data
		}
	}
	for name, data := range cases {
		got, err := prepareImage(data)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if _, ok := map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}[got.mediaType]; !ok ||
			len(got.data) > maxImageReadBytes || got.width > maxPassThroughSide || got.height > maxPassThroughSide {
			t.Errorf("%s: unusable result %s %dx%d %d bytes", name, got.mediaType, got.width, got.height, len(got.data))
		}
		t.Logf("%s: %s %dx%d -> %s %dx%d converted=%v cause=%s", name, got.sourceFormat, got.sourceW, got.sourceH,
			got.mediaType, got.width, got.height, got.converted, got.conversionCause)
	}
}
