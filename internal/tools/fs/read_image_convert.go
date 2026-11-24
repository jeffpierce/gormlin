package fs

import (
	"bytes"
	"encoding/binary"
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
// opens (BMP, TIFF, ICO, AVIF, HEIC, oversized photos) is decoded here and
// re-encoded so the model can still look at it.
const (
	maxPassThroughSide = 8000
	convertedMaxSide   = 2048
)

var passThroughTypes = map[string]string{"png": "image/png", "jpeg": "image/jpeg", "gif": "image/gif", "webp": "image/webp"}

type preparedImage struct {
	data              []byte
	mediaType         string
	sourceFormat      string
	width, height     int
	sourceW, sourceH  int
	converted         bool
	conversionCause   string
}

// prepareImage returns data a provider accepts, converting only when needed.
func prepareImage(data []byte) (preparedImage, error) {
	if icon, ok := largestIconEntry(data); ok {
		data = icon
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		format = "" // a format the registry misses; decodeAny below still tries it
	}
	out := preparedImage{sourceFormat: format, sourceW: cfg.Width, sourceH: cfg.Height, width: cfg.Width, height: cfg.Height}
	if mediaType, ok := passThroughTypes[format]; ok && len(data) <= maxImageReadBytes && cfg.Width <= maxPassThroughSide && cfg.Height <= maxPassThroughSide {
		out.data, out.mediaType = data, mediaType
		return out, nil
	}
	switch _, ok := passThroughTypes[format]; {
	case !ok:
		out.conversionCause = "format_" + format
	case len(data) > maxImageReadBytes:
		out.conversionCause = "too_large_bytes"
	default:
		out.conversionCause = "too_large_pixels"
	}
	img, decoded, err := decodeAny(data)
	if err != nil {
		return preparedImage{}, fmt.Errorf("the image could not be decoded: %w", err)
	}
	if format == "" || out.sourceW == 0 {
		b := img.Bounds()
		out.sourceFormat, out.sourceW, out.sourceH = decoded, b.Dx(), b.Dy()
		out.conversionCause = "format_" + decoded
	}
	for side := convertedMaxSide; side >= 256; side /= 2 {
		scaled := scaleToFit(img, side)
		encoded, mediaType, err := encodeForModel(scaled)
		if err != nil {
			return preparedImage{}, err
		}
		if len(encoded) <= maxImageReadBytes {
			b := scaled.Bounds()
			out.data, out.mediaType, out.width, out.height, out.converted = encoded, mediaType, b.Dx(), b.Dy(), true
			return out, nil
		}
	}
	return preparedImage{}, errors.New("the image is still over 5 MB at 256 px")
}

func scaleToFit(img image.Image, side int) image.Image {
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

// encodeForModel keeps PNG (lossless, right for screenshots) unless a photo
// makes it too big, then uses JPEG.
func encodeForModel(img image.Image) ([]byte, string, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, "", err
	}
	if buf.Len() <= maxImageReadBytes {
		return buf.Bytes(), "image/png", nil
	}
	buf.Reset()
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), "image/jpeg", nil
}

// largestIconEntry returns the biggest image inside a Windows .ico: an
// embedded PNG as is, or a DIB with a BMP file header put in front of it.
func largestIconEntry(data []byte) ([]byte, bool) {
	if len(data) < 6 || binary.LittleEndian.Uint16(data[0:]) != 0 || binary.LittleEndian.Uint16(data[2:]) != 1 {
		return nil, false
	}
	count := int(binary.LittleEndian.Uint16(data[4:]))
	best, bestArea := []byte(nil), -1
	for i := 0; i < count; i++ {
		entry := 6 + 16*i
		if entry+16 > len(data) {
			return nil, false
		}
		w, h := int(data[entry]), int(data[entry+1])
		if w == 0 {
			w = 256
		}
		if h == 0 {
			h = 256
		}
		size := int(binary.LittleEndian.Uint32(data[entry+8:]))
		offset := int(binary.LittleEndian.Uint32(data[entry+12:]))
		if offset < 0 || size <= 0 || offset+size > len(data) || w*h <= bestArea {
			continue
		}
		best, bestArea = data[offset:offset+size], w*h
	}
	if best == nil {
		return nil, false
	}
	if bytes.HasPrefix(best, []byte("\x89PNG")) {
		return best, true
	}
	return dibAsBMP(best)
}

// dibAsBMP turns an icon's DIB (whose height counts the AND mask too) into a BMP file.
func dibAsBMP(dib []byte) ([]byte, bool) {
	if len(dib) < 40 {
		return nil, false
	}
	header := int(binary.LittleEndian.Uint32(dib[0:]))
	bits := int(binary.LittleEndian.Uint16(dib[14:]))
	colors := int(binary.LittleEndian.Uint32(dib[32:]))
	if colors == 0 && bits <= 8 {
		colors = 1 << bits
	}
	fixed := append([]byte(nil), dib...)
	height := int32(binary.LittleEndian.Uint32(fixed[8:]))
	binary.LittleEndian.PutUint32(fixed[8:], uint32(height/2))
	out := make([]byte, 14, 14+len(fixed))
	out[0], out[1] = 'B', 'M'
	binary.LittleEndian.PutUint32(out[2:], uint32(14+len(fixed)))
	binary.LittleEndian.PutUint32(out[10:], uint32(14+header+4*colors))
	return append(out, fixed...), true
}
