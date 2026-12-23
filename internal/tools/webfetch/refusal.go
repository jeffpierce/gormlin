package webfetch

import (
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/browser/readsnap"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// refusalDetail is the typed part of a snapshot or extraction refusal. It is
// measurement and fixed vocabulary only, never page text.
type refusalDetail struct {
	Reason           string `json:"reason,omitempty"`
	SnapshotID       string `json:"snapshot_id,omitempty"`
	MeasuredBytes    int64  `json:"measured_bytes,omitempty"`
	MeasuredComplete *bool  `json:"measured_complete,omitempty"`
	CapBytes         int64  `json:"cap_bytes,omitempty"`
	BudgetMS         int64  `json:"budget_ms,omitempty"`
}

// causeType is the reply's cause_type: a site rule's decision is a policy hold.
func (f *failure) causeType() string {
	if f.code == codeEgressRefused {
		return string(seam.RefusalPolicyHold)
	}
	return ""
}

// Refusal gives a tool that uses Read the facts fetch_page puts in its reply.
func (f *failure) Refusal() (code, causeType, message string) {
	return f.code, f.causeType(), f.message
}

// codeExtract is an extraction that broke (bridge, page script, transfer):
// a fault, not a typed refusal of the page.
const codeExtract = "ERR-WEB-FETCH-EXTRACT"

// The snapshot and extraction refusals, in this tool's ERR-WEB-FETCH- family
// and with the same suffixes read_page uses (ERR-BROWSER-SIZE-LIMIT, ...), so
// one refusal reads the same in both. The shared readsnap/dom word (size_limit,
// cursor_stale, ...) is what the store and the logs below the tool name it.
const (
	codeSizeLimit       = "ERR-WEB-FETCH-SIZE-LIMIT"
	codeTimeBudget      = "ERR-WEB-FETCH-TIME-BUDGET"
	codeSelectorNoMatch = "ERR-WEB-FETCH-SELECTOR-NO-MATCH"
	codeSelectorInvalid = "ERR-WEB-FETCH-SELECTOR-INVALID"
	codeCursorStale     = "ERR-WEB-FETCH-CURSOR-STALE"
	codeCursorInvalid   = "ERR-WEB-FETCH-CURSOR-INVALID"
)

// bridgeTimeout is the code a native read reports when the page did not
// answer within its deadline (internal/browser/cef/read_context.go).
const bridgeTimeout = "timeout"

const fetchAgain = "call " + actionName + " again with url and no cursor to take a fresh snapshot"

// extractFailure maps the one-walk extraction's typed refusals onto this
// tool's codes (SIZE-LIMIT, TIME-BUDGET, SELECTOR-NO-MATCH, SELECTOR-INVALID).
// dom.NativeExtract has already logged them at their level (size_limit and
// time_budget WARN, a native read timeout WARN, selector INFO, a broken walk
// ERROR with its cause).
func extractFailure(err error, selector string) *failure {
	var e *dom.ExtractError
	if !errors.As(err, &e) {
		var coded interface{ ReadErrorCode() string }
		if errors.As(err, &coded) && coded.ReadErrorCode() == bridgeTimeout {
			// The page did not answer a native read in time: an over-time page,
			// as read_page refuses it (ERR-BROWSER-TIME-BUDGET), not a fault.
			return &failure{code: codeTimeBudget,
				message: "the page did not answer a native read within its deadline (size unknown); nothing was returned. Pass a selector to read one part of the page",
				detail:  refusalDetail{Reason: "native_read_deadline"}}
		}
		return &failure{code: codeExtract, message: "the page text could not be extracted: " + err.Error()}
	}
	complete := e.MeasuredComplete
	switch e.Code {
	case dom.ExtractSizeLimit:
		at := ""
		if !complete {
			at = "at least "
		}
		return &failure{code: codeSizeLimit,
			message: fmt.Sprintf("the page text measured %s%d bytes, over the %d-byte snapshot cap; nothing was returned or cut. Pass a selector to read one part of the page", at, e.MeasuredBytes, e.CapBytes),
			detail:  refusalDetail{MeasuredBytes: e.MeasuredBytes, MeasuredComplete: &complete, CapBytes: int64(e.CapBytes)}}
	case dom.ExtractTimeBudget:
		return &failure{code: codeTimeBudget,
			message: fmt.Sprintf("the page text walk ran out of its %d ms budget after %d visited nodes and %d bytes; nothing was returned. Pass a selector to read one part of the page", e.BudgetMS, e.VisitedNodes, e.MeasuredBytes),
			detail:  refusalDetail{MeasuredBytes: e.MeasuredBytes, MeasuredComplete: &complete, BudgetMS: e.BudgetMS}}
	case dom.ExtractSelectorNoMatch:
		no := readsnap.NewSelectorNoMatch(selector)
		return &failure{code: codeSelectorNoMatch, message: fmt.Sprintf("no element matches the selector; %s", no.Hint())}
	case dom.ExtractSelectorInvalid:
		return &failure{code: codeSelectorInvalid, message: "the selector is not valid CSS"}
	}
	return &failure{code: codeExtract, message: "the page text could not be extracted: " + e.Error()}
}

// snapFailure maps a readsnap refusal (a cursor the store will not serve, or
// text over its cap) onto the tool reply. readsnap has logged it (cursor
// refusals INFO, size_limit WARN).
func snapFailure(err error) *failure {
	var e *readsnap.Error
	if !errors.As(err, &e) {
		return &failure{code: codeExtract, message: "the snapshot could not be served: " + err.Error()}
	}
	switch e.Code {
	case readsnap.CodeCursorStale:
		return &failure{code: codeCursorStale, message: fmt.Sprintf("the snapshot this cursor reads is gone (reason %s); %s", e.Reason, fetchAgain),
			detail: refusalDetail{Reason: e.Reason, SnapshotID: e.SnapshotID}}
	case readsnap.CodeCursorInvalid:
		return cursorInvalid(e.Reason)
	case readsnap.CodeSizeLimit:
		complete := true
		return &failure{code: codeSizeLimit,
			message: fmt.Sprintf("the page text is %d bytes, over the %d-byte snapshot cap; nothing was returned or cut. Pass a selector to read one part of the page", e.MeasuredBytes, e.CapBytes),
			detail:  refusalDetail{MeasuredBytes: e.MeasuredBytes, MeasuredComplete: &complete, CapBytes: e.CapBytes}}
	}
	return &failure{code: e.Code, message: e.Error()}
}

func cursorInvalid(reason string) *failure {
	return &failure{code: codeCursorInvalid,
		message: fmt.Sprintf("this cursor was not issued by %s in this Gormlin session for this agent, or was altered (%s); %s", actionName, reason, fetchAgain),
		detail:  refusalDetail{Reason: reason}}
}
