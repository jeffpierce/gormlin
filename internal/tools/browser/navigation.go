package browser

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// Navigation dispatches through the same host authority as toolbar commands.
// Its receipt explicitly does not equate command issuance with page completion.
type Navigation func(context.Context, string, string) seam.BrowserNavigationReceipt

// navigationResult is what the agent sees of a navigation receipt: whether the
// command went out and what the tab shows now. Operation ids, revisions and
// association detail are in the log line written at the same point.
type navigationResult struct {
	Action       string `json:"action"`
	Outcome      string `json:"outcome"`
	Completion   string `json:"completion"`
	RequestedURL string `json:"requested_url,omitempty"`
	ErrorCode    string `json:"error_code,omitempty"`
	Error        string `json:"error,omitempty"`
	URL          string `json:"url,omitempty"`
	Title        string `json:"title,omitempty"`
	Loading      bool   `json:"loading"`
	HTTPStatus   int    `json:"http_status,omitempty"`
}

func viewNavigation(r seam.BrowserNavigationReceipt) navigationResult {
	return navigationResult{
		Action: r.Action, Outcome: r.Outcome, Completion: r.Completion, RequestedURL: r.RequestedURL,
		ErrorCode: r.ErrorCode, Error: r.Error, URL: r.ObservedState.URL, Title: r.ObservedState.Title,
		Loading: r.ObservedState.Loading, HTTPStatus: r.ObservedState.HTTPStatus,
	}
}

func (f *Family) navigation(ctx context.Context, action, url string) (tools.ToolResult, error) {
	if f.Navigation == nil {
		return tools.ToolResult{}, newError(CodeUnknown, action, "navigation authority unavailable", nil)
	}
	receipt := f.Navigation(ctx, action, url)
	slog.InfoContext(ctx, "browser navigation dispatch settled", "module", FamilyModule,
		"receipt", true, "operation_id", receipt.OperationID, "action", action,
		"outcome", receipt.Outcome, "completion", receipt.Completion, "error_code", receipt.ErrorCode,
		"target_id", receipt.TargetID, "generation", receipt.Generation,
		"expected_document_revision", receipt.ExpectedDocumentRevision, "effect_started", receipt.EffectStarted,
		"association", receipt.Association, "observed_revision", receipt.ObservedState.Revision,
		"observed_document_revision", receipt.ObservedState.DocumentRevision)
	result, err := tools.JSONResult(viewNavigation(receipt))
	if err != nil {
		return result, err
	}
	result.IsError = receipt.Outcome == "rejected"
	// The result carries the page title and URL, which the page controls.
	return frameToolResult(ctx, NewWebContentSecurity("browser."+action), result)
}
