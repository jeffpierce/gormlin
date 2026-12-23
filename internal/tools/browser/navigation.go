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
	// Withheld says why the page the tab shows has no address or title here.
	Withheld string `json:"withheld,omitempty"`
}

// viewNavigation never asks or refuses: the command is already out, and the
// page seen after it can still be the one it leaves.
func viewNavigation(ctx context.Context, r seam.BrowserNavigationReceipt) navigationResult {
	view := navigationResult{
		Action: r.Action, Outcome: r.Outcome, Completion: r.Completion, RequestedURL: r.RequestedURL,
		ErrorCode: r.ErrorCode, Error: r.Error, URL: r.ObservedState.URL, Title: r.ObservedState.Title,
		Loading: r.ObservedState.Loading, HTTPStatus: r.ObservedState.HTTPStatus,
	}
	_, titled, named := ruledPage(ctx, view.URL, r.ObservedState.TitleFromFile)
	if !titled {
		view.Title = ""
		diag.UnitFrom(ctx).Set("navigation_title_withheld", "local_page")
	}
	if !named {
		view.URL, view.Withheld = "", protectedPageWithheld
		diag.UnitFrom(ctx).Set("navigation_page_withheld", "local_file_rule")
	}
	return view
}

func (f *Family) navigation(ctx context.Context, action, url string) (tools.ToolResult, error) {
	if f.Navigation == nil {
		return tools.ToolResult{}, newError(CodeUnknown, action, "navigation authority unavailable", nil)
	}
	receipt := f.Navigation(ctx, action, url)
	recordNavigation(diag.UnitFrom(ctx), receipt)
	result, err := tools.JSONResult(viewNavigation(ctx, receipt))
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
	if r.ObservationWait != "" {
		unit.Set("navigation_observation_wait", label(r.ObservationWait))
	}
	if scope := navigationEffectScope(r); scope != "" {
		unit.Set("navigation_effect_scope", scope)
	}
}

// The receipt's evidence contract. Outcome "issued" means the native layer
// accepted the command: that dispatch is the call's effect, and it is
// confirmed. Page completion is a separate claim, settled only when the host
// correlates a load with this command (completion "confirmed", association
// "correlated"); until then what the tab shows is an observation, recorded on
// the event, never an unknown effect of the call. Outcome
// "dispatch_unconfirmed" is for a native call that returns no acceptance:
// nobody knows the command took, so that effect is unknown.
const (
	navigationIssued              = "issued"
	navigationDispatchUnconfirmed = "dispatch_unconfirmed"
)

// navigationEffectScope names what the call's effect state is about.
func navigationEffectScope(r seam.BrowserNavigationReceipt) string {
	switch {
	case r.Outcome == navigationIssued && r.Completion == "confirmed" && r.Association == "correlated":
		return "page_completion"
	case r.Outcome == navigationIssued:
		return "native_dispatch"
	}
	return ""
}

// navigationFailure keeps what the receipt knows of the effect. A dispatch
// interrupted after the native command started may or may not have navigated
// the tab: the result reads as issued-but-interrupted to the model, and the
// unit event is a host failure with an unknown effect, never a committed
// navigation. A rejected navigation never reached the browser. An issued one
// committed its native dispatch (navigationEffectScope); one whose dispatch
// the native layer never acknowledged keeps an unknown effect.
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
	case r.Outcome == navigationDispatchUnconfirmed:
		cause.Type = "dispatch_not_acknowledged"
		cause.Detail = "navigation " + r.Action + " sent; the native layer reported no acceptance"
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
