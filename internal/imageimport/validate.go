package imageimport

import (
	"bytes"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxImagePixels int64 = 16 * 1024 * 1024

type imageInfo struct {
	kind      seam.ContentBlockType
	mediaType string
	width     int
	height    int
}

type imageFailure struct{ code, message string }

func (e imageFailure) Error() string { return e.message }

func inspect(data []byte) (imageInfo, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return imageInfo{}, imageFailure{"invalid_image", "image bytes are not a supported format"}
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 8192 || cfg.Height > 8192 || int64(cfg.Width)*int64(cfg.Height) > maxImagePixels {
		return imageInfo{}, imageFailure{"image_dimensions", "image dimensions exceed the supported limit"}
	}
	mediaType, ok := map[string]string{"png": "image/png", "jpeg": "image/jpeg", "gif": "image/gif", "webp": "image/webp"}[strings.ToLower(format)]
	if !ok {
		return imageInfo{}, imageFailure{"invalid_image", "image bytes are not a supported format"}
	}
	if _, _, err := image.Decode(bytes.NewReader(data)); err != nil {
		return imageInfo{}, imageFailure{"invalid_image", "image bytes could not be decoded"}
	}
	if int64(len(data)) > MaxImageBytes {
		return imageInfo{}, imageFailure{"image_too_large", "image is larger than the 7,500,000 byte image limit"}
	}
	return imageInfo{kind: seam.ContentBlockImage, mediaType: mediaType, width: cfg.Width, height: cfg.Height}, nil
}

func safeBasename(name string) string {
	name = strings.TrimSpace(name)
	name = strings.ReplaceAll(name, "\\", "/")
	name = filepath.Base(name)
	if name == "." || name == ".." || name == "" {
		return "attachment"
	}
	var b strings.Builder
	for _, r := range name {
		if unicode.IsControl(r) || r == '/' || r == '\\' {
			continue
		}
		b.WriteRune(r)
		if b.Len() >= 255 {
			break
		}
	}
	if b.Len() == 0 {
		return "attachment"
	}
	return b.String()
}

func contentBlock(kind seam.ContentBlockType, uri, mediaType string, size int64, filename string) seam.ContentBlock {
	return seam.ContentBlock{Type: kind, URI: uri, MediaType: mediaType, Size: size, Filename: filename}
}
