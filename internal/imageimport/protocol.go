// Package imageimport admits bounded ephemeral attachment bytes (images, text
// documents and PDFs; the package and its wire schema kept their original
// "image" names) into immutable objects.
package imageimport

import "github.com/jeffpierce/gormlin/internal/seam"

const (
	// MaxImageBytes is the largest image: the Anthropic per-image limit.
	MaxImageBytes = 7_500_000
	// MaxFileBytes is the largest attachment of any kind (8 MiB), the
	// reference product's per-file limit. An image is held to MaxImageBytes.
	MaxFileBytes  = 8 << 20
	MaxChunkBytes = 256 * 1024
)

type Request struct {
	Action    string `json:"action"`
	RequestID string `json:"request_id,omitempty"`
	UploadID  string `json:"upload_id,omitempty"`
	DraftID   string `json:"draft_id"`
	Filename  string `json:"filename,omitempty"`
	Size      int64  `json:"size,omitempty"`
	Offset    int64  `json:"offset,omitempty"`
	Data      string `json:"data,omitempty"`
}

type Reply struct {
	UploadID string `json:"upload_id"`
	State    string `json:"state"`
	Offset   int64  `json:"offset"`
	// Attachment is the canonical block for the stored object: an image
	// block for pictures, a document block for text and PDF files.
	Attachment *seam.ContentBlock `json:"attachment,omitempty"`
	Width      int                `json:"width,omitempty"`
	Height     int                `json:"height,omitempty"`
	ErrorCode  string             `json:"error_code,omitempty"`
	Error      string             `json:"error,omitempty"`
}

type Error struct{ Code, Message string }

func (e *Error) Error() string { return e.Message }
