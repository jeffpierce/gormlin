package message

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Protects a running tool turn: an inbox message delivered into a tool round
// was never admitted, so its image on a text-only model becomes a placeholder
// instead of failing the turn after earlier rounds were already sent.
func TestMidTurnInboxImageOnTextOnlyModelIsReplacedNotRefused(t *testing.T) {
	_, _, _, image := imageFixture(t)
	adapter := &textOnlyModelAdapter{fakeAdapter: &fakeAdapter{bindingID: testBindingID}}
	a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	inbox := seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "also this"}, image}}
	req := seam.DispatchRequest{Binding: seam.BindingCoordinate{VendorModelID: "qwen3:1.7b"},
		Command: seam.SendCommand{Input: seam.TextContent("start")},
		WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
			{Sequence: 0, Role: seam.WorkingTurnUser, Content: seam.TextContent("start")},
			{Sequence: 1, Role: seam.WorkingTurnUser, Content: inbox, ControlLinks: []seam.WorkingTurnControlLink{
				{InboxItemID: "item", InboxBlockStart: 0, InboxBlockCount: 2}}},
		}}}
	got, _, err := a.hydrateImages(context.Background(), adapter, req, false)
	if err != nil {
		t.Fatalf("mid-turn inbox image failed the running turn: %v", err)
	}
	if text := got.WorkingTurns.Turns[1].Content.Blocks[1].Text; !strings.Contains(text, "qwen3:1.7b does not accept images") {
		t.Fatalf("mid-turn inbox image was not replaced by the model placeholder: %q", text)
	}
	// The same image in the admitted sequence-zero message is refused by name.
	req.WorkingTurns.Turns = req.WorkingTurns.Turns[:1]
	req.WorkingTurns.Turns[0].Content = inbox
	var refusal *imageRefusal
	if _, _, err = a.hydrateImages(context.Background(), adapter, req, false); !errors.As(err, &refusal) ||
		refusal.reason != reasonImageInputNotAccepted {
		t.Fatalf("admitted newest image = %v; want image_input_not_accepted", err)
	}
}

type imagesRejected struct{}

func (imagesRejected) Error() string            { return "ollama: HTTP status 400" }
func (imagesRejected) ImageInputRejected() bool { return true }

// Protects a conversation whose model facts were unknown: the provider's
// image rejection is retried once with placeholders, unless the newest
// admitted message itself carries the image.
func TestProviderImageRejectionRetriesOnceWithPlaceholders(t *testing.T) {
	store, _, _, image := imageFixture(t)
	var sent []seam.DispatchRequest
	fake := &fakeAdapter{bindingID: testBindingID, behavior: func(_ context.Context, req seam.DispatchRequest, _ seam.StreamSink) (seam.DispatchOutcome, error) {
		sent = append(sent, req)
		if req.History.Entries[0].Input.Blocks[0].Type == seam.ContentBlockImage || len(req.Command.Input.Blocks) > 1 {
			started := true
			return seam.DispatchOutcome{Started: &started, TerminalEventType: seam.StreamMessageFailed}, imagesRejected{}
		}
		return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted, StopReason: seam.StopReasonEndTurn}, nil
	}}
	a := &Authority{imageObjects: store, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	req := seam.DispatchRequest{Binding: seam.BindingCoordinate{VendorModelID: "qwen3:1.7b"},
		Command: seam.SendCommand{Input: seam.TextContent("text only now")},
		History: seam.Transcript{Entries: []seam.TranscriptEntry{{Input: seam.Content{Blocks: []seam.ContentBlock{image}}}}}}
	job := &dispatchJob{op: &opState{}}
	_, err := a.dispatchRecoveringOverflow(context.Background(), job, &imageCapableAdapter{fakeAdapter: fake}, req, &sequencedSink{})
	if err != nil || len(sent) != 2 || !job.providerRejectedImages ||
		!strings.Contains(sent[1].History.Entries[0].Input.Blocks[0].Text, "the provider rejected images for qwen3:1.7b") {
		t.Fatalf("rejection retry: err=%v requests=%d flag=%v", err, len(sent), job.providerRejectedImages)
	}
	sent, job = nil, &dispatchJob{op: &opState{}}
	req.Command.Input = seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "look"}, image}}
	_, err = a.dispatchRecoveringOverflow(context.Background(), job, &imageCapableAdapter{fakeAdapter: fake}, req, &sequencedSink{})
	if !providerRejectedImages(err) || len(sent) != 1 || job.providerRejectedImages {
		t.Fatalf("newest image must keep the provider's named refusal: err=%v requests=%d", err, len(sent))
	}
}
