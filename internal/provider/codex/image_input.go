package codex

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxCodexImageBytes = 32 << 20

type hydratedImage struct {
	Encoding string `json:"encoding"`
	Data     string `json:"data"`
}

func codexImageInput(block seam.ContentBlock) (appserver.UserInput, error) {
	const prefix = "gormlin-objects://sha256/"
	if !strings.HasPrefix(block.URI, prefix) || !validImageMediaType(block.MediaType) || block.Size <= 0 || block.Size > maxCodexImageBytes {
		return appserver.UserInput{}, fmt.Errorf("codex image: canonical object metadata is invalid")
	}
	parts := strings.Split(strings.TrimPrefix(block.URI, prefix), "/")
	if len(parts) != 3 || len(parts[2]) != 64 || parts[0] != parts[2][:2] || parts[1] != parts[2][2:4] {
		return appserver.UserInput{}, fmt.Errorf("codex image: object reference is malformed")
	}
	var payload hydratedImage
	if json.Unmarshal(block.Data, &payload) != nil || payload.Encoding != "base64" || payload.Data == "" {
		return appserver.UserInput{}, fmt.Errorf("codex image: verified transient bytes are unavailable")
	}
	data, err := base64.StdEncoding.Strict().DecodeString(payload.Data)
	if err != nil || int64(len(data)) != block.Size || len(data) > maxCodexImageBytes {
		return appserver.UserInput{}, fmt.Errorf("codex image: transient bytes do not match object size")
	}
	digest := sha256.Sum256(data)
	if hex.EncodeToString(digest[:]) != parts[2] {
		return appserver.UserInput{}, fmt.Errorf("codex image: transient bytes do not match object digest")
	}
	return appserver.ImageInputURL("data:" + block.MediaType + ";base64," + payload.Data), nil
}

func validImageMediaType(mediaType string) bool {
	switch mediaType {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	default:
		return false
	}
}

type imageSlot struct {
	ImageInputSlot int `json:"image_input_slot"`
}

func projectContextImages(packet *contextPacket) ([]appserver.UserInput, error) {
	var images []appserver.UserInput
	var walk func(*seam.Content, int) error
	walk = func(content *seam.Content, depth int) error {
		if content == nil {
			return nil
		}
		if depth > 16 {
			return fmt.Errorf("codex context: content nesting exceeds image projection limit")
		}
		for i := range content.Blocks {
			block := &content.Blocks[i]
			// A named generation failure has no object; it stays as its block.
			if block.Type == seam.ContentBlockImage && !block.GeneratedWithoutObject() {
				input, err := codexImageInput(*block)
				if err != nil {
					return fmt.Errorf("codex context: image block %d: %w", len(images)+1, err)
				}
				images = append(images, input)
				block.URI = ""
				block.Filename = ""
				block.Data, _ = json.Marshal(imageSlot{ImageInputSlot: len(images)})
			}
			if block.ToolResult != nil {
				result := *block.ToolResult
				if err := walk(&result.Content, depth+1); err != nil {
					return err
				}
				block.ToolResult = &result
			}
		}
		return nil
	}
	for i := range packet.HistoricalMessages {
		if err := walk(packet.HistoricalMessages[i].Content, 0); err != nil {
			return nil, err
		}
	}
	if err := walk(packet.CurrentUserInput.Content, 0); err != nil {
		return nil, err
	}
	if len(images) > 0 {
		packet.Type = "gormlin.codex.context.v2"
		packet.ImageInputNote = "Native image inputs follow this context packet in ascending image_input_slot order."
	}
	return images, nil
}

func contentPointer(content seam.Content) *seam.Content {
	copy := cloneContextContent(content)
	return &copy
}

func cloneContextContent(content seam.Content) seam.Content {
	content.Blocks = append([]seam.ContentBlock(nil), content.Blocks...)
	for i := range content.Blocks {
		if content.Blocks[i].ToolResult != nil {
			result := *content.Blocks[i].ToolResult
			result.Content = cloneContextContent(result.Content)
			content.Blocks[i].ToolResult = &result
		}
	}
	return content
}
