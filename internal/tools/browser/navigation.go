package browser

import (
	"context"
	"regexp"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// Navigation dispatches through the same host authority as toolbar commands.
// Its receipt explicitly does not equate command issuance with page completion.
type Navigation func(context.Context, string, string) seam.BrowserNavigationReceipt

// navigationResult is what the agent sees of a navigation receipt: whether the
// command went out and what the tab shows now. Operation ids, revisions and
// association detail are fields on the call's unit event (navigationUnit).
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
	recordNavigation(diag.UnitFrom(ctx), receipt)
	result, err := tools.JSONResult(viewNavigation(receipt))
	if err != nil {
		return result, err
	}
	result.IsError = receipt.Outcome == "rejected"
	// The result carries the page title and URL, which the page controls.
	framed, err := frameToolResult(ctx, NewWebContentSecurity("browser."+action), result)
	if err == nil {
		framed.Failure = navigationFailure(receipt)
	}
	return framed, err
}

// recordNavigation puts the host's navigation receipt on the call's unit event.
func recordNavigation(unit *diag.Unit, r seam.BrowserNavigationReceipt) {
	unit.Set("navigation_operation_id", string(r.OperationID))
	unit.Set("navigation_action", r.Action)
	unit.Set("navigation_outcome", r.Outcome)
	unit.Set("navigation_completion", r.Completion)
	unit.Set("navigation_error_code", r.ErrorCode)
	unit.Set("navigation_target_id", r.TargetID)
	unit.Set("navigation_generation", r.Generation)
	unit.Set("navigation_expected_document_revision", r.ExpectedDocumentRevision)
	unit.Set("navigation_effect_started", r.EffectStarted)
	unit.Set("navigation_association", r.Association)
	unit.Set("navigation_observed_revision", r.ObservedState.Revision)
	unit.Set("navigation_observed_document_revision", r.ObservedState.DocumentRevision)
}

// navigationFailure keeps what the receipt knows of the effect. A dispatch
// interrupted after the native command started may or may not have navigated
// the tab: the result reads as issued-but-interrupted to the model, and the
// unit event is a host failure with an unknown effect, never a committed
// navigation. A rejected navigation never reached the browser. An issued one
// whose completion nobody confirmed keeps an unknown effect too.
func navigationFailure(r seam.BrowserNavigationReceipt) *tools.Failure {
	typ := r.Outcome
	if navigationCodePattern.MatchString(r.ErrorCode) {
		typ = r.ErrorCode
	}
	cause := seam.Cause{Source: "tool.browser", Type: typ}
	switch {
	case r.Outcome == "effect_interrupted" || r.EffectStarted && r.ErrorCode != "" && r.Outcome != "accepted":
		cause.Detail = "navigation " + r.Action + " " + r.Outcome + " after the native command started"
		return &tools.Failure{Kind: tools.FailureHost, Effect: seam.EffectUnknown, Cause: cause}
	case r.Outcome == "rejected":
		return &tools.Failure{Kind: tools.FailureTool, Effect: seam.EffectNone, Cause: cause}
	case r.Outcome == "issued" && r.Completion != "confirmed":
		// The command went out, but the receipt settles only the dispatch: no
		// load callback says this command loaded the document it shows.
		cause.Type = "navigation_not_confirmed"
		cause.Detail = "navigation " + r.Action + " issued; completion " + label(r.Completion) +
			", association " + label(r.Association)
		return &tools.Failure{Kind: tools.FailureTool, Effect: seam.EffectUnknown, Cause: cause}
	}
	return nil
}

func label(s string) string {
	if navigationCodePattern.MatchString(s) {
		return s
	}
	return "unrecognized"
}

var navigationCodePattern = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)
