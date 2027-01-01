package openai

import (
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func hasFilePart(parts []wirePart) bool {
	for _, p := range parts {
		if p.Type == "file" {
			return true
		}
	}
	return false
}

func subscriptionFilePart(block seam.ContentBlock) (wirePart, error) {
	if block.Filename == "" || strings.ContainsAny(block.Filename, "/\\\r\n") || len(block.Filename) > 255 {
		return wirePart{}, refuse("invalid_file_name")
	}
	switch block.MediaType {
	case "application/pdf", "text/plain", "text/csv", "text/markdown":
	default:
		return wirePart{}, refuse("file_type_unsupported")
	}
	var payload struct{ Encoding, Data string }
	if len(block.Data) == 0 || json.Unmarshal(block.Data, &payload) != nil || payload.Encoding != "base64" || payload.Data == "" {
		return wirePart{}, refuse("file_data_invalid")
	}
	if len(payload.Data) > 20_000_000*4/3+8 {
		return wirePart{}, refuse("file_too_large")
	}
	decoded, err := base64.StdEncoding.Strict().DecodeString(payload.Data)
	if err != nil || len(decoded) == 0 {
		return wirePart{}, refuse("file_data_invalid")
	}
	if len(decoded) > 20_000_000 {
		return wirePart{}, refuse("file_too_large")
	}
	if block.Size > 0 && block.Size != int64(len(decoded)) {
		return wirePart{}, refuse("file_data_invalid")
	}
	return wirePart{Type: "file", Filename: block.Filename, FileData: "data:" + block.MediaType + ";base64," + payload.Data}, nil
}
