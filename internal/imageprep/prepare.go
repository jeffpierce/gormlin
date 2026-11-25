// Package imageprep turns any image a viewer opens into one a provider takes.
// fs read (a file on disk) and the composer's attachment import (a photo from
// the phone or the desktop) both use it, so an image the agent can read is an
// image the person can attach, at any size or format a phone produces.
package imageprep

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	"image/png"

	_ "golang.org/x/image/bmp"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

// Providers take PNG, JPEG, GIF and WebP up to about 5 MB and 8000 px a side,
// and models read best at about 1568-2048 px. Anything else an image viewer
// opens (BMP, TIFF, ICO, AVIF, HEIC, a 48-megapixel phone photo) is decoded
// here and re-encoded so the model can still look at it.
const (
	// MaxBytes is the largest single image providers accept as input.
	MaxBytes        = 5 << 20
	PassThroughSide = 8000
	ConvertedSide   = 2048
	// MaxPixels refuses only what cannot be opened safely. A 200 MP phone photo
	// (Samsung Ultra, 16320x12240) decodes to ~300 MB; 512 MP leaves room for
	// stitched panoramas while keeping a decode under ~2 GB in the worst format.
	MaxPixels = 512 << 20
)

var passThroughTypes = map[string]string{"png": "image/png", "jpeg": "image/jpeg", "gif": "image/gif", "webp": "image/webp"}

// Prepared is the image to store and send, and what it was made from.
type Prepared struct {
	Data             []byte
	MediaType        string
	SourceFormat     string
	Width, Height    int
	SourceW, SourceH int
	Converted        bool
	// ConversionCause says why it was re-encoded (format_<x>, too_large_bytes,
	// too_large_pixels); empty when passed through.
	ConversionCause string
	// Orientation is the EXIF orientation applied while converting (1 = none).
	Orientation int
}

// Prepare returns data a provider accepts, converting only when needed.
func Prepare(data []byte) (Prepared, error) {
	if icon, ok := largestIconEntry(data); ok {
		data = icon
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		format = "" // a format the registry misses; DecodeAny below still tries it
	}
	if int64(cfg.Width)*int64(cfg.Height) > MaxPixels {
		return Prepared{}, fmt.Errorf("the image is %d x %d, over the %d megapixels that can be opened safely", cfg.Width, cfg.Height, MaxPixels>>20)
	}
	out := Prepared{SourceFormat: format, SourceW: cfg.Width, SourceH: cfg.Height, Width: cfg.Width, Height: cfg.Height, Orientation: 1}
	if mediaType, ok := passThroughTypes[format]; ok && len(data) <= MaxBytes && cfg.Width <= PassThroughSide && cfg.Height <= PassThroughSide {
		out.Data, out.MediaType = data, mediaType
		return out, nil
	}
	switch _, ok := passThroughTypes[format]; {
	case !ok:
		out.ConversionCause = "format_" + format
	case len(data) > MaxBytes:
		out.ConversionCause = "too_large_bytes"
	default:
		out.ConversionCause = "too_large_pixels"
	}
	img, decoded, err := DecodeAny(data)
	if err != nil {
		return Prepared{}, fmt.Errorf("the image could not be decoded: %w", err)
	}
	if format == "" || out.SourceW == 0 {
		b := img.Bounds()
		out.SourceFormat, out.SourceW, out.SourceH = decoded, b.Dx(), b.Dy()
		out.ConversionCause = "format_" + decoded
	}
	// Re-encoding drops the EXIF block a phone uses to say "this photo is
	// sideways", so the rotation is applied to the (already scaled) pixels.
	if out.SourceFormat == "jpeg" {
		out.Orientation = jpegOrientation(data)
	}
	for side := ConvertedSide; side >= 256; side /= 2 {
		scaled := applyOrientation(ScaleToFit(img, side), out.Orientation)
		encoded, mediaType, err := encodeFor(scaled, out.SourceFormat == "jpeg" || out.SourceFormat == "heic" || out.SourceFormat == "avif")
		if err != nil {
			return Prepared{}, err
		}
		if len(encoded) <= MaxBytes {
			b := scaled.Bounds()
			out.Data, out.MediaType, out.Width, out.Height, out.Converted = encoded, mediaType, b.Dx(), b.Dy(), true
			return out, nil
		}
	}
	return Prepared{}, errors.New("the image is still over 5 MB at 256 px")
}

// ScaleToFit shrinks img so neither side exceeds side.
func ScaleToFit(img image.Image, side int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= side && h <= side {
		return img
	}
	if w >= h {
		h, w = max(1, h*side/w), side
	} else {
		w, h = max(1, w*side/h), side
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), img, b, xdraw.Over, nil)
	return dst
}

// EncodeForModel keeps PNG (lossless, right for screenshots) unless a photo
// makes it too big, then uses JPEG.
func EncodeForModel(img image.Image) ([]byte, string, error) { return encodeFor(img, false) }

// encodeFor goes straight to JPEG for a photo (a phone JPEG or HEIC), which
// PNG would only make several times larger.
func encodeFor(img image.Image, photo bool) ([]byte, string, error) {
	var buf bytes.Buffer
	if !photo {
		if err := png.Encode(&buf, img); err != nil {
			return nil, "", err
		}
		if buf.Len() <= MaxBytes {
			return buf.Bytes(), "image/png", nil
		}
		buf.Reset()
	}
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 88}); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), "image/jpeg", nil
}
