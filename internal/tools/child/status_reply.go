package child

import (
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/childreport"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type executionView struct {
	WorkOriginID          seam.OpaqueID             `json:"work_origin_id"`
	ChildConversationID   seam.OpaqueID             `json:"child_conversation_id"`
	ChildAgentID          seam.OpaqueID             `json:"child_agent_id"`
	AcceptedOperationID   seam.OpaqueID             `json:"accepted_operation_id,omitempty"`
	InvocationID          seam.OpaqueID             `json:"invocation_id,omitempty"`
	ControlOperationID    seam.OpaqueID             `json:"control_operation_id,omitempty"`
	Model                 *routeIDs                 `json:"model,omitempty"`
	State                 string                    `json:"state"`
	Active                bool                      `json:"active"`
	Archived              bool                      `json:"archived,omitempty"`
	CreatedAt             time.Time                 `json:"created_at"`
	EffectStartedAt       *time.Time                `json:"effect_started_at,omitempty"`
	TerminalAt            *time.Time                `json:"terminal_at,omitempty"`
	Outcome               seam.Outcome              `json:"outcome,omitempty"`
	Error                 *compactFailure           `json:"error,omitempty"`
	FinalReport           string                    `json:"final_report,omitempty"`
	FinalReportState      string                    `json:"final_report_state"`
	FinalReportTruncated  bool                      `json:"final_report_truncated,omitempty"`
	FullReportLocation    *reportLocation           `json:"full_report_location,omitempty"`
	OutcomeSources        []seam.ChildOutcomeSource `json:"outcome_sources,omitempty"`
	OutcomeSourcesHasMore bool                      `json:"outcome_sources_has_more,omitempty"`
}

func executionReply(status conversation.ChildStatus) (executionView, []tools.Block) {
	snapshot := status.Execution
	view := executionView{WorkOriginID: status.Admission.WorkOriginID, ChildConversationID: snapshot.CurrentTarget.ConversationID,
		ChildAgentID: snapshot.CurrentTarget.StandingAgentID, Archived: status.Archived,
		State: retainedExecutionState(status.JobState), CreatedAt: status.Admission.CreatedAt,
		OutcomeSources: status.Sources.Sources, OutcomeSourcesHasMore: status.Sources.HasMore, FinalReportState: "absent"}
	if !snapshot.Enrollment.CreatedAt.IsZero() {
		view.CreatedAt = snapshot.Enrollment.CreatedAt
		view.State, view.ControlOperationID = "pending", view.WorkOriginID
	}
	inv := snapshot.Invocation
	switch {
	case inv != nil:
		view.AcceptedOperationID, view.InvocationID = inv.Accepted.OperationID, inv.InvocationID
		view.ControlOperationID, view.Model = inv.Accepted.OperationID, routeView(inv.Accepted.SelectedRouteModel)
		view.State, view.Active, view.EffectStartedAt, view.TerminalAt = inv.State, inv.Active, inv.EffectStartedAt, inv.TerminalAt
		if inv.Result != nil {
			view.Outcome, view.Error = inv.Result.Outcome, failure(inv.Result.Error)
			text, _ := childreport.FinalTextForResult(inv.Result)
			view.setFinalReport(text, view.ChildConversationID)
			return view, executionImageBlocks(snapshot)
		}
		if !inv.Active && status.RetainedResult != nil && status.RetainedResult.Source.OperationID == inv.Accepted.OperationID {
			images := view.addRetainedReport(status.RetainedResult)
			return view, images
		}
	case snapshot.Stop != nil:
		view.State, view.Outcome, view.TerminalAt = "stopped", snapshot.Stop.Outcome, &snapshot.Stop.CreatedAt
	case snapshot.Decision != nil:
		view.State, view.Outcome, view.TerminalAt = "not_admitted", snapshot.Decision.Outcome, &snapshot.Decision.CreatedAt
		view.Error = failure(snapshot.Decision.Observation.Error)
	case status.RetainedResult != nil:
		images := view.addRetainedReport(status.RetainedResult)
		return view, images
	}
	return view, nil
}

// A running or held job file alone cannot prove a current invocation.
func retainedExecutionState(state string) string {
	switch state {
	case jobfiles.StateRunning, jobfiles.StateHeld:
		return "unobserved"
	case jobfiles.StateDone:
		return "completed"
	default:
		return state
	}
}

func (view *executionView) addRetainedReport(result *seam.ChildResultObservation) []tools.Block {
	view.Outcome, view.Error = result.Outcome, failure(result.Error)
	// A retained reference can explicitly say that the provider's final
	// answer is unavailable. Only pre-reference observations use legacy
	// response ordering.
	content := result.FinalAssistantContent
	if result.FinalAssistantReport == nil {
		content, _ = childreport.FinalAssistantContent(result.Response, nil, result.Source.OperationID)
	}
	if content == nil {
		return nil
	}
	var text strings.Builder
	for _, block := range content.Blocks {
		if block.Type == seam.ContentBlockText {
			text.WriteString(block.Text)
		}
	}
	conversationID := result.Child.ConversationID
	if result.ResponseKept != nil {
		conversationID = result.ResponseKept.ConversationID
	}
	view.setFinalReport(text.String(), conversationID)
	return reportImageBlocks(content)
}

func (view *executionView) setFinalReport(text string, conversationID seam.OpaqueID) {
	if text == "" {
		return
	}
	view.FinalReport, view.FinalReportTruncated = childreport.BoundUTF8(text, childreport.MaxReportBytes)
	if view.FinalReportTruncated {
		view.FullReportLocation = &reportLocation{view.WorkOriginID, conversationID}
	}
	view.FinalReportState = "partial"
	if view.Outcome == seam.OutcomeCompleted {
		view.FinalReportState = "completed"
	}
}

// executionImageBlocks returns generated images as immutable object references
// beside the JSON status result. The image bytes stay in objects.Store.
func executionImageBlocks(snapshot seam.WorkExecutionSnapshot) []tools.Block {
	if snapshot.Invocation == nil || snapshot.Invocation.Result == nil {
		return nil
	}
	content, _ := childreport.FinalAssistantContentForResult(snapshot.Invocation.Result)
	return reportImageBlocks(content)
}

func reportImageBlocks(content *seam.Content) []tools.Block {
	if content == nil {
		return nil
	}
	images := childreport.ImageReferences(*content)
	blocks := make([]tools.Block, 0, len(images))
	for _, image := range images {
		blocks = append(blocks, tools.Block{Type: tools.BlockTypeImage, MediaType: image.MediaType,
			URI: image.URI, Filename: image.Filename, Size: image.Size, Generated: image.Generated})
	}
	return blocks
}
