package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const (
	// FamilyName is the tool name advertised to the provider.
	FamilyName = "browser"

	// Typed error codes. CodeUnknown/CodeDenied reuse the fs family's exact
	// stable strings (internal/tools/fs/family.go) since both are the same
	// tools-contract vocabulary (ERR-TOOL-*). CodeTarget and CodeCapture are
	// new to this family (hazard refusal and
	// black-capture rules).
	CodeUnknown = "ERR-TOOL-UNKNOWN"
	CodeDenied  = "ERR-TOOL-DENIED"
	CodeTarget  = "ERR-BROWSER-TARGET"
	CodeCapture = "ERR-BROWSER-CAPTURE"
	// CodeInputRefused: the host refused a native input unit by name before
	// dispatching it; nothing reached the page.
	CodeInputRefused = "ERR-BROWSER-INPUT-REFUSED"
)

// Error is this family's typed error, matching the fs family's shape
// (internal/tools/fs/family.go's Error) so callers can errors.As across both
// families identically.
type Error struct {
	Code    string
	Action  string
	Message string
	Hazard  string // set only for CodeTarget: HazardCovered/HazardOffViewport/HazardDisabled
	Cause   error
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Hazard != "" {
		return fmt.Sprintf("%s (%s): %s [hazard=%s]", e.Code, e.Action, e.Message, e.Hazard)
	}
	if e.Action != "" {
		return fmt.Sprintf("%s (%s): %s", e.Code, e.Action, e.Message)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *Error) Unwrap() error { return e.Cause }

func newError(code, action, message string, cause error) *Error {
	return &Error{Code: code, Action: action, Message: message, Cause: cause}
}

func newTargetError(action string, target Target) *Error {
	return &Error{
		Code:    CodeTarget,
		Action:  action,
		Message: fmt.Sprintf("target is not safe to drive: %s", target.Reason),
		Hazard:  target.Hazard,
	}
}

// FamilyDefinition is the single advertised definition for the browser
// family: a flat, closed schema carrying every action's fields (the fs
// family's precedent, internal/tools/fs/family.go's FamilyDefinition).
func FamilyDefinition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name: FamilyName,
		Description: "Browser actions against the embedded CEF engine: navigate, read_page, read_accessibility_tree, audit_accessibility, measure_contrast, " +
			"click_selector, type_into_selector, select_option, evaluate, scroll, screenshot, new_tab, list_tabs, switch_tab, close_tab, handle_dialog, back, forward, reload, stop, or home. " +
			"Browser input ownership is a host control: an idle lease expiry releases physical input but preserves the standing Allow agent grant. If Take the wheel or Stop agent revoked the grant, only the human may restore it; Watch it work resumes only the exact still-live displaced operation, while Allow agent applies to newly accepted operations only. Ownership refusal errors report the observed cause and timing. " +
			"new_tab creates and activates a tab through the existing tab owner; optional url defaults to about:blank. Its issued receipt confirms tab registration/native dispatch, not document completion. " +
			"scroll takes direction up/down/left/right and a positive integer CSS-pixel amount; it converts to platform CEF wheel units and issues a native wheel at the viewport center. wheel_conversion discloses native units and nominal pixel quantization. Readback observes document offsets and the nearest scrollable ancestor under the wheel target; the result names which moved, and no observed movement is reported as scroll_no_effect. " +
			"For navigation, issued confirms native command dispatch only. A new_document_observed wait is an independent observation, not proof that this command loaded it; completion stays not_confirmed. An absent http_status means no HTTP status was observed in the latest native phase. Use read_page to inspect the current document. " +
			"expected_context is OPTIONAL. For an initial/current selected-page read, omit the entire expected_context field: {\"action\":\"read_page\",\"format\":\"text\"}. Do not send {} or put tab_id/target_id there. To pin an earlier native context against replacement, copy the exact execution_context returned by an earlier page/accessibility read; a stale pin refuses rather than selecting a successor. " +
			"read_page returns document_ready_state from the same DOM evaluation as URL/title/content, carrying the page's own value (bounded) when it is outside loading, interactive, complete, and unavailable when it cannot be read. Its host_snapshot is a separate, non-atomic host observation; document association remains not_correlated. " +
			"read_page text selects a readable main/article when found, otherwise the body, and returns at most 20000 characters per call. A long page continues: when the result has next_offset, call read_page again with offset=next_offset (format=text only) to read the following page of the same readable text; pages join with no gap or overlap, and next_offset is absent on the last page. total_chars is the full text length when the walk reached the end of the page, and is absent when a walk limit stopped it first (then truncation_reasons names the limit; paging reaches roughly the first 300000 characters of a page). Elements format preserves its content array and also returns readable_text for noninteractive status/receipt text. Both formats include content_scope and same-evaluation viewport offsets. Reads are instantaneous observations: document_ready_state complete does not confirm an input effect or a pending HTTP response. Read again to observe asynchronous results. truncated reports output, walk, or visibility limits encountered during the read, not completeness of every page region. " +
			"Form fields read as they are now: the text shows what a text box or text area currently holds in place, and in elements format each input, textarea and select carries value (a select's chosen option text; value_truncated when cut) and checkbox/radio carry checked. A password, hidden or file input, a field whose autocomplete names a card (cc-*), one-time-code or password, and a field the page masks are never read: the element carries value_withheld with that reason instead of value. form_values counts the fields read and withheld. " +
			"After type_into_selector, automatic readback reports observed with a value, withheld with readback_withheld_reason and no value, or failed/unavailable when it could not be read in the target context. Withholding does not cancel authorized typing or submit; an empty ordinary value is observed as an empty string. " +
			"limits.root_candidate_scan_limited reports only the root-selection heuristic. read_accessibility_tree returns Chromium-computed main-frame roles, names, and states. " +
			"audit_accessibility runs bundled axe-core; measure_contrast reads computed CSS for a selector. " +
			"list_tabs returns each open tab's id, url, title, loading, pinned and active state. switch_tab (tab_id) makes that tab the one every other action drives and the operator sees. close_tab (tab_id) closes it; a pinned tab must be unpinned first, and closing the last tab navigates it to the Home page instead. The page may ask before it closes: the receipt is then pending with error_code close_waits_on_dialog and list_tabs shows that tab's beforeunload dialog (handle_dialog accept leaves and the tab closes, dismiss keeps it). " +
			"A page can block in a JavaScript alert, confirm, prompt or beforeunload dialog: list_tabs then shows that tab's dialog (kind, origin, bounded message), and page actions are refused with ERR-BROWSER-DIALOG until handle_dialog (dialog_action accept or dismiss; text is a prompt's answer; optional tab_id, default the active tab) answers it. Navigation actions clear it. " +
			"stop cancels the active tab's load; home navigates it to the operator's configured home page. " +
			"select_option picks an option of a native select element by option_text and/or option_value (match_mode exact or contains, default exact) and reports whether the select's value read back as that option; for a custom dropdown use click_selector on it and then on its option. " +
			"evaluate runs script in the active page: one JavaScript expression, or an immediately-invoked function for several statements. It returns the value as JSON text with its type; a Promise is not awaited, a throw comes back as an error message, and a script that does not parse fails as evaluation_failed. It acts with the page's own authority, so use it deliberately." +
			"Interactive and root runs drive the operator's visible browser. A spawned child or DAG worker drives an invisible one-page browser of its own with a fresh profile (no operator logins or tabs), released when its run ends; there new_tab, read_accessibility_tree, audit_accessibility and measure_contrast are unavailable.",
		InputSchema: []byte(browserSchema),
	}
}

var browserSchema = `{"type":"object","additionalProperties":false,"required":["action"],"properties":{` +
	`"action":{"type":"string","enum":["navigate","read_page","read_accessibility_tree","audit_accessibility","measure_contrast","click_selector","type_into_selector","scroll","screenshot","new_tab","back","forward","reload","stop","home","list_tabs","switch_tab","close_tab","select_option","evaluate","handle_dialog"]},` +
	`"dialog_action":{"type":"string","enum":["accept","dismiss"]},` +
	`"direction":{"type":"string","enum":["up","down","left","right"]},` +
	`"amount":{"type":"integer","minimum":1,"maximum":2147483647},` +
	`"url":{"type":"string"},` +
	`"format":{"type":"string","enum":["text","elements"]},` +
	`"offset":{"type":"integer","minimum":0,"description":"read_page format=text only: character offset into the readable text to start at (default 0). Pass the previous result next_offset to read the next 20000-character page."},` +
	`"expected_context":{"type":"object","description":"Optional native-context pin. Omit this entire field for an initial/current selected-page read. If supplied, copy all four fields from a previous result.execution_context; do not send an empty object, tab_id or target_id.","additionalProperties":false,"required":["browser_id","frame_id","renderer_id","context_id"],"properties":{` +
	`"browser_id":{"type":"integer","minimum":1,"maximum":2147483647},` +
	`"frame_id":{"type":"string","minLength":1,"maxLength":128},` +
	`"renderer_id":{"type":"string","minLength":1,"maxLength":128},` +
	`"context_id":{"type":"string","minLength":1,"maxLength":128}}},` +
	`"selector":{"type":"string"},` +
	`"text":{"type":"string"},` +
	`"tab_id":{"type":"string","minLength":1,"maxLength":128},` +
	`"option_text":{"type":"string"},` +
	`"option_value":{"type":"string"},` +
	`"match_mode":{"type":"string","enum":["exact","contains"]},` +
	`"script":{"type":"string","minLength":1,"maxLength":` + strconv.Itoa(dom.MaxScriptUnits) + `},` +
	`"submit":{"type":"boolean"}` +
	`}}`

// Family holds the resolved dependencies this family's actions need. The
// join constructs one Family (BrowserHost from internal/browser/cef, DOM from
// internal/browser/dom, Objects from the immutable object store) and registers it.
type Family struct {
	AdmitMutation    func(context.Context, string) (context.Context, error)
	ReadHostSnapshot func() ReadHostSnapshot
	Navigation       Navigation
	NewTab           NewTab
	ListTabs         ListTabs
	SwitchTab        TabChange
	CloseTab         TabChange
	// AnswerDialog answers a pending page JavaScript dialog (nil: none can be answered).
	AnswerDialog DialogAnswer
	Host         BrowserHost
	DOM          DOM
	Objects      *objects.Store
	Policy       tools.Policy
	// GuardTarget refuses an action aimed at a secure tab (nil: no secure tabs).
	GuardTarget GuardTarget
}

// Dispatch decodes one family call after Registry.Run has made the shared tier
// decision, then delegates to the action functions in actions.go.
func (f *Family) Dispatch(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
	var params map[string]any
	if err := json.Unmarshal(call.Arguments, &params); err != nil || params == nil {
		if err == nil {
			err = fmt.Errorf("arguments must be a JSON object")
		}
		return tools.ToolResult{}, newError(CodeUnknown, "", "browser arguments are invalid", err)
	}

	action, ok := params["action"].(string)
	if !ok || action == "" {
		return tools.ToolResult{}, newError(CodeUnknown, "", "browser action is required", nil)
	}
	if !knownAction(action) {
		return tools.ToolResult{}, newError(CodeUnknown, action, fmt.Sprintf("unknown browser action %q", action), nil)
	}
	if action == "scroll" {
		if _, _, err := scrollArguments(params); err != nil {
			return tools.ToolResult{}, newError(CodeUnknown, action, err.Error(), err)
		}
	}
	if action == "new_tab" {
		if _, err := newTabURL(params); err != nil {
			return tools.ToolResult{}, newError(CodeUnknown, action, err.Error(), err)
		}
	}

	if f.GuardTarget != nil && action != "list_tabs" && action != "new_tab" {
		if err := f.GuardTarget(ctx, action, stringParam(params, "tab_id")); err != nil {
			return tools.ToolResult{}, err
		}
	}

	if pageAction(action) {
		if err := f.refuseBlockedPage(ctx, action); err != nil {
			return tools.ToolResult{}, err
		}
	}

	execution := tools.ExecutionContextFrom(ctx)
	execution.ToolCallID = call.ID
	ctx = tools.WithExecutionContext(ctx, execution)
	if mutatingAction(action) {
		if f.AdmitMutation == nil {
			return tools.ToolResult{}, newError(CodeDenied, action, "browser ownership authority unavailable", nil)
		}
		var err error
		ctx, err = f.AdmitMutation(ctx, action)
		if err != nil {
			return tools.ToolResult{}, newError(CodeDenied, action, err.Error(), err)
		}
	}

	logActionDispatch(ctx, action, params)

	switch action {
	case "navigate":
		return f.navigate(ctx, params)
	case "new_tab":
		return f.newTab(ctx, params)
	case "read_page":
		return f.readPage(ctx, params)
	case "read_accessibility_tree":
		return f.readAccessibilityTree(ctx, params)
	case "audit_accessibility":
		return f.auditAccessibility(ctx, params)
	case "measure_contrast":
		return f.measureContrast(ctx, params)
	case "click_selector":
		return f.clickSelector(ctx, params)
	case "scroll":
		return f.scroll(ctx, params)
	case "type_into_selector":
		return f.typeIntoSelector(ctx, params)
	case "screenshot":
		if execution.OperationID == "" {
			return tools.ToolResult{}, newError(CodeCapture, action, "host operation identity is unavailable", nil)
		}
		return f.screenshot(ctx, string(execution.OperationID), call.ID)
	case "list_tabs":
		return f.listTabs(ctx)
	case "switch_tab", "close_tab":
		return f.changeTab(ctx, action, params)
	case "handle_dialog":
		return f.handleDialog(ctx, params)
	case "select_option":
		return f.selectOption(ctx, params)
	case "evaluate":
		return f.evaluate(ctx, params)
	case "stop", "home":
		return f.navigation(ctx, action, "")
	case "back":
		return f.navigation(ctx, "back", "")
	case "forward":
		return f.navigation(ctx, "forward", "")
	case "reload":
		return f.navigation(ctx, "reload", "")
	default:
		// Unreachable: knownAction already filtered to this exact set.
		return tools.ToolResult{}, newError(CodeUnknown, action, fmt.Sprintf("unhandled browser action %q", action), nil)
	}
}

func knownAction(action string) bool {
	switch action {
	case "navigate", "new_tab", "read_page", "read_accessibility_tree", "audit_accessibility", "measure_contrast", "click_selector", "type_into_selector", "scroll", "screenshot", "back", "forward", "reload", "stop", "home", "list_tabs", "switch_tab", "close_tab", "select_option", "evaluate", "handle_dialog":
		return true
	default:
		return false
	}
}

func stringParam(params map[string]any, key string) string {
	value, _ := params[key].(string)
	return value
}

func requireString(params map[string]any, key string) (string, error) {
	value := stringParam(params, key)
	if value == "" {
		return "", fmt.Errorf("%s is required", key)
	}
	return value, nil
}

func optionalBool(params map[string]any, key string) bool {
	value, _ := params[key].(bool)
	return value
}
