// Package imageimport admits bounded ephemeral image bytes into immutable objects.
package imageimport

import "github.com/jeffpierce/gormlin/internal/seam"

const (
	MaxFileBytes  = 7_500_000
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
	UploadID  string             `json:"upload_id"`
	State     string             `json:"state"`
	Offset    int64              `json:"offset"`
	Image     *seam.ContentBlock `json:"image,omitempty"`
	Width     int                `json:"width,omitempty"`
	Height    int                `json:"height,omitempty"`
	ErrorCode string             `json:"error_code,omitempty"`
	Error     string             `json:"error,omitempty"`
}

type Error struct{ Code, Message string }

func (e *Error) Error() string { return e.Message }
