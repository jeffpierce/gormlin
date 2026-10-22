package openai

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestResponsesTextDoneEventsReconcileExactlyOnce(t *testing.T) {
	stream := "data: {\"type\":\"response.output_text.delta\",\"item_id\":\"msg_1\",\"content_index\":0,\"delta\":\"Hi\"}\n\n" +
		"data: {\"type\":\"response.output_text.done\",\"item_id\":\"msg_1\",\"content_index\":0,\"text\":\"Hi!\"}\n\n" +
		"data: {\"type\":\"response.content_part.added\",\"item_id\":\"msg_1\",\"content_index\":1,\"part\":{\"type\":\"output_text\",\"text\":\"\"}}\n\n" +
		"data: {\"type\":\"response.content_part.done\",\"item_id\":\"msg_1\",\"content_index\":1,\"part\":{\"type\":\"output_text\",\"text\":\" there\"}}\n\n" +
		"data: {\"type\":\"response.output_text.done\",\"item_id\":\"msg_1\",\"content_index\":2,\"text\":\" tail\"}\n\n" +
		"data: {\"type\":\"response.output_item.done\",\"item\":{\"id\":\"msg_1\",\"type\":\"message\",\"content\":[" +
		`{"type":"output_text","text":"Hi!"},{"type":"output_text","text":" there"},{"type":"output_text","text":" tail"}]}}` + "\n\n" +
		"data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[" +
		`{"id":"msg_1","type":"message","content":[{"type":"output_text","text":"Hi!"},{"type":"output_text","text":" there"},{"type":"output_text","text":" tail"}]}]}}` + "\n\n"
	sink := &recordingSink{}
	req := seam.DispatchRequest{Command: seam.SendCommand{Stream: true, MessageID: "message"}}
	_, err := (&Adapter{}).responses(context.Background(), req, sink, strings.NewReader(stream), seam.DispatchOutcome{})
	if err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	for _, event := range sink.events {
		if event.EventType != seam.StreamContentDelta || event.Delta == nil {
			continue
		}
		for _, block := range event.Delta.Blocks {
			if block.Type == seam.ContentBlockText {
				got.WriteString(block.Text)
			}
		}
	}
	if got.String() != "Hi! there tail" {
		t.Fatalf("text delivered more or less than once: %q", got.String())
	}
}
