package bridge

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func orphanHeldError(cause string) seam.TypedError {
	return seam.TypedError{Code: seam.CodeOrphanHeld, Message: "held",
		UnderlyingCause: seam.UnderlyingCause{Source: "conversation.journal", Type: cause}}
}

// ERR-ORPHAN-HELD is one code for several distinct host states. Its reply and
// receipt carry the journal's exact cause so "the request is gone" does not read
// like a page-side coordination fault.
func TestTypedCauseDetailCarriesOnlyTheOrphanHoldCause(t *testing.T) {
	if got := typedCauseDetail(orphanHeldError("dispatch_missing")); got != "dispatch_missing" {
		t.Fatalf("dispatch_missing detail = %q", got)
	}
	pointer := orphanHeldError("competing_dispatch")
	if got := typedCauseDetail(&pointer); got != "competing_dispatch" {
		t.Fatalf("pointer detail = %q", got)
	}
	busy := seam.TypedError{Code: seam.CodeConversationBusy,
		UnderlyingCause: seam.UnderlyingCause{Source: "conversation.journal", Type: "operation_still_active"}}
	if got := typedCauseDetail(busy); got != "" {
		t.Fatalf("a non-orphan code exposed a detail: %q", got)
	}
	for _, cause := range []string{"", "Not A Cause", "UPPER", strings.Repeat("a", 65)} {
		if got := typedCauseDetail(orphanHeldError(cause)); got != "" {
			t.Fatalf("unqualified cause %q reached the detail: %q", cause, got)
		}
	}
	if got := typedCauseDetail(nil); got != "" {
		t.Fatalf("nil error exposed a detail: %q", got)
	}
}

func TestTypedCauseDetailCarriesHeldJobResolutionCause(t *testing.T) {
	for _, cause := range []string{"parent_work_ended", "parent_conversation_gone", "parent_status_unreadable", "manual_inbox_unavailable", "resolution_in_progress"} {
		err := seam.TypedError{Code: seam.CodeJobConflict, Message: "The held result cannot be delivered.",
			UnderlyingCause: seam.UnderlyingCause{Source: "internal/jobs", Type: cause}}
		if got := typedCauseDetail(err); got != cause {
			t.Fatalf("held result cause detail = %q, want %q", got, cause)
		}
	}
	spoofed := seam.TypedError{Code: seam.CodeJobConflict,
		UnderlyingCause: seam.UnderlyingCause{Source: "other", Type: "parent_work_ended"}}
	if got := typedCauseDetail(spoofed); got != "" {
		t.Fatalf("untrusted source exposed held result detail %q", got)
	}
}

func TestBridgeErrorReplyAndReceiptCarryTheOrphanHoldCause(t *testing.T) {
	seen := Envelope{Kind: KindQuery, SchemaVersion: seam.SchemaOrphanInspect, CorrelationID: "corr-orphan"}
	_, payload := ErrorReplyCauseDetail("corr-orphan", seam.CodeOrphanHeld, "The exact retained request is unavailable.",
		seam.RefusalPolicyHold, "dispatch_missing", seen)
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal orphan-held reply: %v", err)
	}
	var decoded struct {
		Payload struct {
			CauseType   string `json:"cause_type"`
			CauseDetail string `json:"cause_detail"`
		} `json:"payload"`
	}
	if err = json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("decode orphan-held reply: %v", err)
	}
	if decoded.Payload.CauseType != string(seam.RefusalPolicyHold) || decoded.Payload.CauseDetail != "dispatch_missing" {
		t.Fatalf("reply cause_type=%q cause_detail=%q", decoded.Payload.CauseType, decoded.Payload.CauseDetail)
	}
	attrs := refusalReplyAttrs(seen, seam.CodeOrphanHeld, "held", seam.RefusalPolicyHold, "dispatch_missing")
	found := false
	for i := 0; i+1 < len(attrs); i += 2 {
		if attrs[i] == "cause_detail" && attrs[i+1] == "dispatch_missing" {
			found = true
		}
	}
	if !found {
		t.Fatalf("receipt attrs lack cause_detail: %v", attrs)
	}
}

// A reply with no producer detail must not grow a cause_detail field.
func TestBridgeErrorReplyOmitsAnEmptyOrphanHoldCause(t *testing.T) {
	seen := Envelope{Kind: KindQuery, SchemaVersion: seam.SchemaOrphanInspect, CorrelationID: "corr-orphan"}
	_, payload := ErrorReplyCause("corr-orphan", seam.CodeOrphanHeld, "held", seam.RefusalPolicyHold, seen)
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal reply: %v", err)
	}
	var fields struct {
		Payload map[string]json.RawMessage `json:"payload"`
	}
	if err = json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("decode reply: %v", err)
	}
	if _, present := fields.Payload["cause_detail"]; present {
		t.Fatalf("an empty detail reached the wire: %s", raw)
	}
}
