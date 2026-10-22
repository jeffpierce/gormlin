package openai

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestImageEncodesBothPaths(t *testing.T) {
	block := seam.ContentBlock{Type: seam.ContentBlockImage, MediaType: "image/png", Data: json.RawMessage(`{"encoding":"base64","data":"aGk="}`)}
	b := requestBuilder{calls: map[seam.OpaqueID]seam.ToolCall{}}
	if err := b.turn("user", seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "look"}, block}}); err != nil {
		t.Fatal(err)
	}
	chat, _ := json.Marshal(map[string]any{"model": "m", "messages": b.messages})
	resp, err := encodeResponsesRequest(chat)
	if err != nil || !strings.Contains(string(resp), `"content":[{"text":"look","type":"input_text"},{"image_url":"data:image/png;base64,aGk=","type":"input_image"}]`) {
		t.Fatalf("responses: %v %s", err, resp)
	}
	out, _ := json.Marshal(chatMessages(b.messages))
	if !strings.Contains(string(out), `{"image_url":{"url":"data:image/png;base64,aGk="},"type":"image_url"}`) {
		t.Fatalf("chat: %s", out)
	}
	if n, by := countImages([]json.RawMessage{json.RawMessage(`{"content":[{"type":"input_image","image_url":"data:image/png;base64,aGk="}]}`)}); n != 1 || by != 2 {
		t.Fatalf("count %d %d", n, by)
	}
}
