package tools

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Block is one ordered part of a rich tool result. Data remains raw bytes in
// process; the seam conversion at the message join owns the wire format.
//
// The fields are the clean-room equivalent of the quarry's ContentBlock
// (C:/Users/jeffr/projects/gormlin-app/internal/agent/tools/result.go:11-30),
// narrowed to the text, JSON, and image payloads this registry exposes.
type Block struct {
	Type      string               `json:"type"`
	Text      string               `json:"text,omitempty"`
	Data      []byte               `json:"data,omitempty"`
	MediaType string               `json:"media_type,omitempty"`
	URI       string               `json:"uri,omitempty"`
	Filename  string               `json:"filename,omitempty"`
	Size      int64                `json:"size,omitempty"`
	Generated *seam.GeneratedMedia `json:"generated,omitempty"`
}

const (
	BlockTypeText  = "text"
	BlockTypeImage = "image"
	BlockTypeJSON  = "json"
)

// MarshalResult is the canonical JSON serializer for tool results. The
// SetEscapeHTML(false) choice and newline trim are ported from the quarry's
// result.go:40-61. Ticket #118 established that HTML escaping is wasteful for
// this non-HTML context; Encoder.Encode's newline is removed to retain the
// pre-existing byte shape.
func MarshalResult(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", fmt.Errorf("marshal result: %w", err)
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

// TextResult creates a single text block and keeps Content as its text-only
// rendering for callers that have not joined rich blocks yet.
func TextResult(text string) ToolResult {
	return ToolResult{
		Content: text,
		Blocks:  []Block{{Type: BlockTypeText, Text: text}},
	}
}

// JSONResult creates a JSON block. Text is the stable human/provider rendering
// while Data retains the unescaped JSON bytes for the seam conversion.
func JSONResult(value any) (ToolResult, error) {
	text, err := MarshalResult(value)
	if err != nil {
		return ToolResult{}, err
	}
	data := []byte(text)
	return ToolResult{
		Content: text,
		Blocks: []Block{{
			Type: BlockTypeJSON,
			Text: text,
			Data: append([]byte(nil), data...),
		}},
	}, nil
}

// ImageResult creates an image block. URI, Filename, and any out-of-band
// artifact metadata are added by the artifact-aware caller after Store.Put;
// Size is known immediately even when Data is later replaced by URI.
func ImageResult(data []byte, mediaType string) ToolResult {
	copyData := append([]byte(nil), data...)
	return ToolResult{
		Blocks: []Block{{
			Type:      BlockTypeImage,
			Data:      copyData,
			MediaType: mediaType,
			Size:      int64(len(copyData)),
		}},
	}
}

// SHA256Hex computes the SHA-256 hash of data and returns lowercase hex. This
// is ported from the quarry's result.go:111-114 and is used by optimistic
// concurrency checks in file tools.
func SHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return fmt.Sprintf("%x", sum)
}
