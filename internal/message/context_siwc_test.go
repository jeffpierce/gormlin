package message

import (
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestSubscriptionSummaryReserve(t *testing.T) {
	sink := &summarySink{estimatedLimit: 2}
	emit := func(text string) error {
		return sink.Emit(seam.StreamEvent{EventType: seam.StreamContentDelta,
			Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: text}}}})
	}
	if err := emit("123456"); err != nil {
		t.Fatal(err)
	}
	if err := emit("7"); !errors.Is(err, errContextSummaryOutputCapped) || sink.text.String() != "123456" {
		t.Fatalf("over-budget delta retained or unreported: %q, %v", sink.text.String(), err)
	}
}
