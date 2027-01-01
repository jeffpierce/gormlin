package imageimport

import (
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/imageprep"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type imageInfo struct {
	kind      seam.ContentBlockType
	mediaType string
	width     int
	height    int
	// prepared is set for an image: what is stored and sent (the upload itself,
	// or the photo scaled and re-encoded so a provider takes it).
	prepared *imageprep.Prepared
}

type imageFailure struct{ code, message string }

func (e imageFailure) Error() string { return e.message }

// inspect turns any image a phone or desktop produces (a 48-megapixel photo,
// HEIC, AVIF, BMP, TIFF, ICO) into one a provider takes, the same way fs read
// does (internal/imageprep). An image is refused only when it cannot be
// decoded at all, or is too big to open safely (over 256 megapixels).
func inspect(data []byte) (imageInfo, error) {
	prepared, err := imageprep.Prepare(data)
	if err != nil {
		return imageInfo{}, imageFailure{"invalid_image", "This image could not be opened: " + err.Error()}
	}
	if prepared.Width <= 0 || prepared.Height <= 0 {
		return imageInfo{}, imageFailure{"invalid_image", "This image has no pixels."}
	}
	return imageInfo{kind: seam.ContentBlockImage, mediaType: prepared.MediaType, width: prepared.Width, height: prepared.Height, prepared: &prepared}, nil
}

// isPhoneImage: an ISO media container branded HEIC/HEIF or AVIF, which
// content sniffing does not call an image.
func isPhoneImage(data []byte) bool {
	if len(data) < 12 || string(data[4:8]) != "ftyp" {
		return false
	}
	switch string(data[8:12]) {
	case "avif", "avis", "heic", "heix", "hevc", "hevx", "heim", "heis", "mif1", "msf1":
		return true
	}
	return false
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
		if !unicode.IsControl(r) && r != '/' && r != '\\' {
			b.WriteRune(r)
		}
	}
	name = b.String()
	if name == "" {
		return "attachment"
	}
	if len(name) <= 255 {
		return name
	}
	ext := filepath.Ext(name)
	for len(ext) > 254 {
		_, n := utf8.DecodeLastRuneInString(ext)
		ext = ext[:len(ext)-n]
	}
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	for len(stem)+len(ext) > 255 {
		_, n := utf8.DecodeLastRuneInString(stem)
		stem = stem[:len(stem)-n]
	}
	return stem + ext
}

func contentBlock(kind seam.ContentBlockType, uri, mediaType string, size int64, filename string) seam.ContentBlock {
	return seam.ContentBlock{Type: kind, URI: uri, MediaType: mediaType, Size: size, Filename: filename}
}
