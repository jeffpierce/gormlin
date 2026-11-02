package imageimport

import (
	"net/http"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// textTypes maps a filename extension to the media type recorded for a UTF-8
// text attachment. Any other extension is plain text: the content decides
// whether a file is text, the extension only names the type.
var textTypes = map[string]string{
	".md": "text/markdown", ".markdown": "text/markdown", ".json": "application/json",
	".csv": "text/csv", ".tsv": "text/tab-separated-values", ".html": "text/html", ".htm": "text/html",
	".xml": "application/xml", ".yaml": "application/yaml", ".yml": "application/yaml",
	".toml": "application/toml", ".css": "text/css", ".js": "text/javascript", ".mjs": "text/javascript",
	".ts": "text/typescript", ".tsx": "text/typescript", ".go": "text/x-go", ".rs": "text/x-rust",
	".py": "text/x-python", ".sh": "text/x-shellscript", ".sql": "application/sql",
}

// classify decides what an uploaded file is from its bytes: a decodable
// image, a PDF, or UTF-8 text. Anything else is refused by naming the type
// that was detected, so the operator sees why.
func classify(filename string, data []byte) (imageInfo, error) {
	detected := http.DetectContentType(data)
	switch {
	case detected == "image/png" || detected == "image/jpeg" || detected == "image/gif" || detected == "image/webp":
		return inspect(data)
	case strings.HasPrefix(detected, "image/"):
		return imageInfo{}, imageFailure{"unsupported_type", "images of type " + detected + " cannot be attached; PNG, JPEG, GIF and WebP are supported"}
	case detected == "application/pdf":
		return imageInfo{kind: seam.ContentBlockDocument, mediaType: "application/pdf"}, nil
	}
	// DetectContentType calls UTF-8 text with a NUL byte or binary markers
	// binary; a plain UTF-8 file with no NUL is text whatever it is named.
	if utf8.Valid(data) && !containsNUL(data) {
		mediaType := textTypes[strings.ToLower(filepath.Ext(filename))]
		if mediaType == "" {
			mediaType = "text/plain"
		}
		return imageInfo{kind: seam.ContentBlockDocument, mediaType: mediaType}, nil
	}
	return imageInfo{}, imageFailure{"unsupported_type", "files of type " + detected + " cannot be attached; images, PDFs and UTF-8 text files are supported"}
}

func containsNUL(data []byte) bool {
	for _, b := range data {
		if b == 0 {
			return true
		}
	}
	return false
}
