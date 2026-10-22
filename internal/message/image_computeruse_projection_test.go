package message

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestComputerUseScreenshotProjectionKeepsNewestAndUserImage(t *testing.T) {
	store, _, data, image := imageFixture(t)
	reader := &countingImageReader{reader: store}
	var logs bytes.Buffer
	a := &Authority{imageObjects: reader, log: slog.New(slog.NewTextHandler(&logs, nil))}
	userImage := image
	userImage.Filename = "user-image.png"
	screenshot := image
	screenshot.Filename = ""

	turns := []seam.WorkingTurn{{Sequence: 0, Role: seam.WorkingTurnUser,
		Content: seam.Content{Blocks: []seam.ContentBlock{userImage}}}}
	callIDs := []seam.OpaqueID{"computer-call-1", "computer-call-2", "computer-call-3"}
	for _, callID := range callIDs {
		turns = append(turns,
			seam.WorkingTurn{Sequence: uint64(len(turns)), Role: seam.WorkingTurnAssistant,
				Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse,
					ToolCall: &seam.ToolCall{ID: callID, Name: computerUseToolName}}}}},
			seam.WorkingTurn{Sequence: uint64(len(turns) + 1), Role: seam.WorkingTurnUser,
				Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolResult,
					ToolResult: &seam.ToolResult{ToolCallID: callID,
						Content: seam.Content{Blocks: []seam.ContentBlock{screenshot}}}}}}},
		)
	}
	req := seam.DispatchRequest{Command: seam.SendCommand{Envelope: seam.Envelope{OperationID: "op-screenshot"}},
		WorkingTurns: &seam.WorkingTurnSequence{Turns: turns}}
	canonical := imageWireJSON(t, req)
	got, report, err := a.hydrateImages(context.Background(), &imageCapableAdapter{fakeAdapter: &fakeAdapter{}}, req, false)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(canonical, imageWireJSON(t, req)) {
		t.Fatal("provider projection changed canonical working turns")
	}
	if report.computerUse.kept != 1 || report.computerUse.omitted != 2 ||
		report.computerUse.omittedBytes != 2*image.Size {
		t.Fatalf("computer_use screenshot trim = %+v; want kept=1 omitted=2 and the two saved sizes", report.computerUse)
	}
	if reader.calls != 2 {
		t.Fatalf("resolved %d objects; only the user image and newest screenshot should be read", reader.calls)
	}
	assertHydratedImage(t, got.WorkingTurns.Turns[0].Content.Blocks[0], userImage, data)
	for i, callID := range callIDs {
		resultTurn := got.WorkingTurns.Turns[2+i*2]
		result := resultTurn.Content.Blocks[0].ToolResult
		block := result.Content.Blocks[0]
		if i < 2 {
			if block.Type != seam.ContentBlockText || block.Text !=
				"\n[earlier computer_use screenshot omitted: newer screenshot below]\n" {
				t.Fatalf("older screenshot for %s was not replaced in the provider projection: %+v", callID, block)
			}
			continue
		}
		assertHydratedImage(t, block, screenshot, data)
	}
	a.observeComputerUseScreenshotTrim(context.Background(), req, report, "attempt-3")
	for _, field := range []string{"message: computer_use screenshots trimmed", "operation_id=op-screenshot", "attempt_id=attempt-3",
		"kept=1", "omitted=2", "omitted_bytes="} {
		if !strings.Contains(logs.String(), field) {
			t.Fatalf("screenshot receipt missing %q: %s", field, logs.String())
		}
	}
}
