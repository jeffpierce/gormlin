package child

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestExecutionImageBlocksCarryReferencesAndGeneratedMetadata(t *testing.T) {
	sequence := uint64(4)
	operationID := seam.OpaqueID("subagent-operation")
	hash := strings.Repeat("b", 64)
	image := seam.ContentBlock{Type: seam.ContentBlockImage, URI: "gormlin-objects://sha256/bb/bb/" + hash,
		MediaType: "image/png", Filename: "result.png", Size: 42, Data: []byte(`{"encoding":"base64","data":"not copied"}`),
		Generated: &seam.GeneratedMedia{Tool: seam.GeneratedToolGeminiInlineData, Model: "gemini-image", Generator: "gemini-image",
			AccountID: "payer-account"}}
	result := &seam.Result{Envelope: seam.Envelope{OperationID: operationID},
		WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{{Sequence: sequence,
			Role: seam.WorkingTurnAssistant, Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "Done."}, image}}}}},
		FinalAssistantReport: &seam.AssistantReportReference{Kind: seam.AssistantReportWorkingTurn, WorkingTurnSequence: &sequence}}
	snapshot := seam.WorkExecutionSnapshot{Invocation: &seam.WorkInvocation{Accepted: seam.Accepted{Envelope: seam.Envelope{OperationID: operationID}}, Result: result}}
	blocks := executionImageBlocks(snapshot)
	if len(blocks) != 1 || blocks[0].Type != tools.BlockTypeImage || blocks[0].Data != nil || blocks[0].URI != image.URI || blocks[0].Size != image.Size {
		t.Fatalf("child status image block=%+v", blocks)
	}
	if blocks[0].Generated == nil || blocks[0].Generated.AccountID != "payer-account" || blocks[0].Generated.SourceOperationID != operationID {
		t.Fatalf("generated image provenance was not preserved: %+v", blocks[0].Generated)
	}
}

func TestExecutionReplyReadOnlyViewOfArchivedChild(t *testing.T) {
	sequence := uint64(1)
	coordinate := seam.ConversationCoordinate{ConversationID: "child", StandingAgentID: "worker"}
	fullResponse := seam.TextContent("commentary")
	report := seam.TextContent("saved final report")
	status := conversation.ChildStatus{
		Admission: seam.ChildAdmission{WorkOriginID: "origin", Child: coordinate},
		Execution: seam.WorkExecutionSnapshot{CurrentTarget: coordinate},
		Archived:  true, JobState: "done",
		RetainedResult: &seam.ChildResultObservation{Child: coordinate, Outcome: seam.OutcomeCompleted,
			Response: &fullResponse, FinalAssistantContent: &report,
			FinalAssistantReport: &seam.AssistantReportReference{Kind: seam.AssistantReportWorkingTurn, WorkingTurnSequence: &sequence}},
	}
	view, _ := executionReply(status)
	if !view.Archived || view.State != "completed" || view.Active || view.AcceptedOperationID != "" || view.ControlOperationID != "" {
		t.Fatalf("archived child has incorrect state or a fabricated live authority: %+v", view)
	}
	if view.FinalReport != "saved final report" || view.FinalReportState != "completed" || view.Outcome != seam.OutcomeCompleted {
		t.Fatalf("archived child lost its qualified report: %+v", view)
	}
}
