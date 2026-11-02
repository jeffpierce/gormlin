package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	BrowserActionNavigate           = "navigate"
	BrowserActionHome               = "home"
	BrowserActionBack               = "back"
	BrowserActionForward            = "forward"
	BrowserActionReload             = "reload"
	BrowserActionStop               = "stop"
	BrowserActionState              = "state"
	BrowserActionNewTab             = "new_tab"
	BrowserActionCloseTab           = "close_tab"
	BrowserActionSwitchTab          = "switch_tab"
	BrowserActionReopenClosedTab    = "reopen_closed_tab"
	BrowserActionSetTabPinned       = "set_tab_pinned"
	BrowserActionMoveTab            = "move_tab"
	BrowserActionToggleBookmark     = "toggle_bookmark"
	BrowserActionRecordAnswer       = "record_answer_ref"
	BrowserActionCloseAnswer        = "close_answer_ref"
	BrowserActionRetryHistory       = "retry_history"
	BrowserActionSaveAnswerPalace   = "save_answer_palace"
	BrowserActionAnswerPalaceState  = "answer_palace_state"
	BrowserActionPrepareAnswerPrime = "prepare_answer_prime"
	BrowserActionAnswerPrimeState   = "answer_prime_state"
)

var browserControlActions = map[string]struct{}{
	BrowserActionNavigate: {}, BrowserActionHome: {}, BrowserActionBack: {}, BrowserActionForward: {},
	BrowserActionReload: {}, BrowserActionStop: {}, BrowserActionState: {},
	BrowserActionNewTab: {}, BrowserActionCloseTab: {}, BrowserActionSwitchTab: {},
	BrowserActionReopenClosedTab: {}, BrowserActionSetTabPinned: {}, BrowserActionMoveTab: {}, BrowserActionToggleBookmark: {},
	BrowserActionRecordAnswer: {}, BrowserActionCloseAnswer: {}, BrowserActionRetryHistory: {},
	BrowserActionSaveAnswerPalace: {}, BrowserActionAnswerPalaceState: {},
	BrowserActionPrepareAnswerPrime: {}, BrowserActionAnswerPrimeState: {},
	"take_wheel": {}, "resume_agent": {}, "allow_agent": {}, "stop_agent": {},
	BrowserActionReloadHard: {}, BrowserActionCloseOtherTabs: {}, BrowserActionFind: {}, BrowserActionStopFind: {},
	BrowserActionDownloadOpen: {}, BrowserActionDownloadShow: {}, BrowserActionDownloadCancel: {}, BrowserActionDownloadClear: {},
	BrowserActionDownloadPause: {}, BrowserActionDownloadResume: {},
	BrowserActionPageZoomIn: {}, BrowserActionPageZoomOut: {}, BrowserActionPageZoomReset: {},
	BrowserActionBookmarkRemove: {}, BrowserActionHistoryRemove: {}, BrowserActionHistoryClear: {},
	BrowserActionPagePermissionAllowOnce: {}, BrowserActionPagePermissionAlways: {}, BrowserActionPagePermissionBlock: {},
	BrowserActionPagePermissionDismiss: {}, BrowserActionPagePermissionForget: {},
}

type BrowserControlEvent struct {
	Endpoint                 seam.SurfaceEndpoint `json:"-"`
	ExpectedOwnerRevision    *uint64              `json:"expected_owner_revision,omitempty"`
	ExpectedOwnerOperationID seam.OpaqueID        `json:"expected_owner_operation_id"`
	Action                   string               `json:"action"`
	ExpectedDocumentRevision *uint64              `json:"expected_document_revision,omitempty"`
	URL                      string               `json:"url,omitempty"`
	TabID                    string               `json:"tab_id,omitempty"`
	Pinned                   *bool                `json:"pinned,omitempty"`
	ToIndex                  *int                 `json:"to_index,omitempty"`
	ActiveTabID              string               `json:"active_tab_id,omitempty"`
	AnswerID                 string               `json:"answer_id,omitempty"`
	ConversationID           string               `json:"conversation_id,omitempty"`
	RequestID                string               `json:"request_id,omitempty"`
	OperationID              string               `json:"operation_id,omitempty"`
	ObservedURL              string               `json:"observed_url,omitempty"`
	AnswerState              string               `json:"answer_state,omitempty"`
	DownloadID               *uint32              `json:"download_id,omitempty"`
	Origin                   string               `json:"origin,omitempty"`
	Permission               string               `json:"permission,omitempty"`
	Query                    string               `json:"query,omitempty"`
	Forward                  *bool                `json:"forward,omitempty"`
	FindNext                 *bool                `json:"find_next,omitempty"`
	TargetID                 string               `json:"target_id"`
	Generation               uint64               `json:"generation"`
}

type BrowserKeyboardShortcut struct {
	ReceiptID  string `json:"receipt_id"`
	Key        string `json:"key"`
	Action     string `json:"action"`
	TargetID   string `json:"target_id"`
	Generation uint64 `json:"generation"`
	Outcome    string `json:"outcome"`
	ErrorCode  string `json:"error_code,omitempty"`
}

type BrowserControlResult struct {
	InputOwner    seam.BrowserOwnership          `json:"input_owner"`
	Action        string                         `json:"action"`
	Observation   seam.BrowserObservation        `json:"observation"`
	Navigation    *seam.BrowserNavigationReceipt `json:"navigation,omitempty"`
	Outcome       string                         `json:"outcome"`
	ErrorCode     string                         `json:"error_code,omitempty"`
	TargetID      string                         `json:"target_id"`
	Generation    uint64                         `json:"generation"`
	Attached      bool                           `json:"attached"`
	URL           string                         `json:"url,omitempty"`
	Title         string                         `json:"title,omitempty"`
	Loading       bool                           `json:"loading"`
	CanGoBack     bool                           `json:"can_go_back"`
	CanGoForward  bool                           `json:"can_go_forward"`
	Error         string                         `json:"error,omitempty"`
	Tabs          []seam.BrowserTab              `json:"tabs,omitempty"`
	ActiveTabID   string                         `json:"active_tab_id,omitempty"`
	HistoryStatus seam.BrowserHistoryStatus      `json:"history_status"`
	History       []seam.BrowserHistoryEntry     `json:"history,omitempty"`
	Bookmarks     []seam.BrowserBookmark         `json:"bookmarks,omitempty"`
	Answers       []seam.BrowserAnswerReference  `json:"answers,omitempty"`
	AnswerPalace  *seam.BrowserAnswerPalaceSave  `json:"answer_palace,omitempty"`
	AnswerPrime   *seam.BrowserAnswerPrimeState  `json:"answer_prime,omitempty"`
	Keyboard      *BrowserKeyboardShortcut       `json:"keyboard_shortcut,omitempty"`
	Downloads     []BrowserDownload              `json:"downloads,omitempty"`
	Find          *BrowserFind                   `json:"find,omitempty"`
	// PagePermissions are requests waiting on the operator; Popups are open
	// page popup windows; PagePermissionRules are the stored decisions.
	PagePermissions     []BrowserPagePermission   `json:"page_permissions,omitempty"`
	Popups              []BrowserPopup            `json:"popups,omitempty"`
	PagePermissionRules []seam.PagePermissionRule `json:"page_permission_rules,omitempty"`
	// SourceProgress is absent until the host has observed a qualified page
	// read by an accepted operation against this exact target/generation.
	SourceProgress *seam.BrowserSourceProgress `json:"source_progress,omitempty"`
}

func (r *Router) routeBrowserControl(env Envelope, deps Deps, log *slog.Logger) {
	var cmd BrowserControlEvent
	if err := json.Unmarshal(env.Payload, &cmd); err != nil {
		r.replyError(env, seam.CodeProtocolUnqualified, "malformed browser.control payload: "+err.Error(), log)
		return
	}
	if _, ok := browserControlActions[cmd.Action]; !ok {
		r.replyError(env, seam.CodeProtocolUnqualified, "unknown browser control action: "+cmd.Action, log)
		return
	}
	currentOwnerAction := cmd.Action == "take_wheel" || cmd.Action == "stop_agent"
	if cmd.Action != BrowserActionState && !currentOwnerAction && (cmd.TargetID == "" || cmd.Generation == 0) {
		r.replyError(env, seam.CodeProtocolUnqualified, "browser control target and generation are required", log)
		return
	}
	if cmd.Action == BrowserActionNavigate && cmd.URL == "" {
		r.replyError(env, seam.CodeProtocolUnqualified, "browser navigate url is required", log)
		return
	}
	if (cmd.Action == BrowserActionCloseTab || cmd.Action == BrowserActionSwitchTab || cmd.Action == BrowserActionSetTabPinned || cmd.Action == BrowserActionMoveTab) && cmd.TabID == "" {
		r.replyError(env, seam.CodeProtocolUnqualified, "browser tab id is required", log)
		return
	}
	if cmd.Action == BrowserActionCloseOtherTabs && cmd.TabID == "" {
		r.replyError(env, seam.CodeProtocolUnqualified, "browser tab id is required", log)
		return
	}
	if cmd.Action == BrowserActionFind && cmd.Query == "" {
		r.replyError(env, seam.CodeProtocolUnqualified, "browser find query is required", log)
		return
	}
	if (cmd.Action == BrowserActionDownloadOpen || cmd.Action == BrowserActionDownloadShow || cmd.Action == BrowserActionDownloadCancel || cmd.Action == BrowserActionDownloadPause || cmd.Action == BrowserActionDownloadResume) && cmd.DownloadID == nil {
		r.replyError(env, seam.CodeProtocolUnqualified, "browser download id is required", log)
		return
	}
	if (cmd.Action == BrowserActionBookmarkRemove || cmd.Action == BrowserActionHistoryRemove) && cmd.URL == "" {
		r.replyError(env, seam.CodeProtocolUnqualified, "browser "+cmd.Action+" url is required", log)
		return
	}
	if pagePermissionAction(cmd.Action) && cmd.RequestID == "" {
		r.replyError(env, seam.CodeProtocolUnqualified, "browser page permission request id is required", log)
		return
	}
	if cmd.Action == BrowserActionPagePermissionForget && (cmd.Origin == "" || cmd.Permission == "") {
		r.replyError(env, seam.CodeProtocolUnqualified, "browser page permission origin and permission are required", log)
		return
	}
	if cmd.Action == BrowserActionMoveTab && cmd.ToIndex == nil {
		r.replyError(env, seam.CodeProtocolUnqualified, "browser tab destination index is required", log)
		return
	}
	if cmd.Action == BrowserActionSetTabPinned && cmd.Pinned == nil {
		r.replyError(env, seam.CodeProtocolUnqualified, "browser pinned value is required", log)
		return
	}
	if cmd.Action == BrowserActionRecordAnswer && (cmd.AnswerID == "" || cmd.TabID == "" || cmd.ConversationID == "" || cmd.RequestID == "" || cmd.OperationID == "" || cmd.ObservedURL == "") {
		r.replyError(env, seam.CodeProtocolUnqualified, "browser answer reference fields are required", log)
		return
	}
	if (cmd.Action == BrowserActionCloseAnswer || cmd.Action == BrowserActionSaveAnswerPalace || cmd.Action == BrowserActionAnswerPalaceState || cmd.Action == BrowserActionPrepareAnswerPrime || cmd.Action == BrowserActionAnswerPrimeState) && cmd.AnswerID == "" {
		r.replyError(env, seam.CodeProtocolUnqualified, "browser answer id is required", log)
		return
	}
	if deps.BrowserControl == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "browser control not wired", log)
		return
	}
	if deps.Endpoint != nil {
		cmd.Endpoint = *deps.Endpoint
	}
	if (cmd.Action == "resume_agent" || cmd.Action == "allow_agent") && cmd.ExpectedOwnerRevision == nil {
		r.replyError(env, seam.CodeProtocolUnqualified, "browser owner revision is required", log)
		return
	}
	lane := seam.LaneCommand
	if cmd.Action == BrowserActionState || cmd.Action == BrowserActionRetryHistory || cmd.Action == BrowserActionAnswerPalaceState || cmd.Action == BrowserActionPrepareAnswerPrime || cmd.Action == BrowserActionAnswerPrimeState {
		lane = seam.LaneDiagnostic
	}
	if cmd.Action == BrowserActionStop || cmd.Action == "take_wheel" || cmd.Action == "stop_agent" {
		lane = seam.LaneCancel
	}
	ok, rej := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		result, err := deps.BrowserControl(ctx, cmd)
		if err != nil {
			log.Error("bridge: browser.control failed", "action", cmd.Action, "error_type", fmt.Sprintf("%T", err), "error", err.Error())
			r.replyError(env, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		kind, out := Outbound(KindReply, SchemaBrowserControl, env.CorrelationID, result)
		log.Info("bridge: reply", "schema", SchemaBrowserControl, "action", cmd.Action, "outcome", result.Outcome)
		r.post(kind, out, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rej, log)
	}
}
