package webfetch

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/browser/readsnap"
)

// codedReadError stands in for the native bridge's typed error
// (internal/browser/cef ReadError), which reports its code this way.
type codedReadError struct{ code string }

func (e codedReadError) Error() string         { return "native read: " + e.code }
func (e codedReadError) ReadErrorCode() string { return e.code }

// Every snapshot and extraction refusal comes back in this tool's
// ERR-WEB-FETCH- family with read_page's suffix, and a native read that ran
// out of time is an over-time page, not an extraction fault.
func TestRefusalCodesMatchTheReadPageFamily(t *testing.T) {
	cases := []struct {
		name string
		got  *failure
		want string
	}{
		{"size_limit from the walk", extractFailure(&dom.ExtractError{Code: dom.ExtractSizeLimit, MeasuredBytes: 9 << 20, CapBytes: 8 << 20}, ""), "ERR-WEB-FETCH-SIZE-LIMIT"},
		{"time_budget from the walk", extractFailure(&dom.ExtractError{Code: dom.ExtractTimeBudget, BudgetMS: 3000}, ""), "ERR-WEB-FETCH-TIME-BUDGET"},
		{"bridge timeout", extractFailure(fmt.Errorf("pull chunk 3: %w", codedReadError{"timeout"}), ""), "ERR-WEB-FETCH-TIME-BUDGET"},
		{"bridge fault", extractFailure(codedReadError{"evaluation_failed"}, ""), codeExtract},
		{"untyped fault", extractFailure(errors.New("boom"), ""), codeExtract},
		{"selector no match", extractFailure(&dom.ExtractError{Code: dom.ExtractSelectorNoMatch}, "#nope"), "ERR-WEB-FETCH-SELECTOR-NO-MATCH"},
		{"selector invalid", extractFailure(&dom.ExtractError{Code: dom.ExtractSelectorInvalid}, "[["), "ERR-WEB-FETCH-SELECTOR-INVALID"},
		{"stale cursor", snapFailure(&readsnap.Error{Code: readsnap.CodeCursorStale, Reason: string(readsnap.ReasonUnknown)}), "ERR-WEB-FETCH-CURSOR-STALE"},
		{"invalid cursor", snapFailure(&readsnap.Error{Code: readsnap.CodeCursorInvalid, Reason: readsnap.InvalidSignature}), "ERR-WEB-FETCH-CURSOR-INVALID"},
		{"size_limit from the store", snapFailure(&readsnap.Error{Code: readsnap.CodeSizeLimit, MeasuredBytes: 9 << 20, CapBytes: 8 << 20}), "ERR-WEB-FETCH-SIZE-LIMIT"},
	}
	for _, c := range cases {
		if c.got.code != c.want {
			t.Errorf("%s: code %s, want %s (%s)", c.name, c.got.code, c.want, c.got.message)
		}
	}
	timeout := extractFailure(codedReadError{"timeout"}, "")
	if !strings.Contains(timeout.message, "Pass a selector") || timeout.detail.Reason != "native_read_deadline" {
		t.Errorf("bridge timeout refusal gives no workable next step: %+v", timeout)
	}
}

func TestSiteRefusalNamesTheSite(t *testing.T) {
	const text = "Blocked by your site rules: other.example is not on the allowlist."
	for aux, code := range map[int]string{1: codeEgressRefused, 0: codeEgressCheck} {
		f := new(outcome).apply(Event{Kind: EventSiteRefused, Aux: aux, Text: text})
		if f == nil || f.code != code || f.message != text {
			t.Errorf("aux %d: %+v", aux, f)
		}
	}
}
