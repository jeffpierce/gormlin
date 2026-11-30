package seam

import "testing"

func TestUnitOutcomeVocabulary(t *testing.T) {
	must := map[UnitOutcome]bool{
		UnitOutcomeCompleted: false, UnitOutcomeNoop: false, UnitOutcomeRefused: false, UnitOutcomeHeld: false,
		UnitOutcomeCancelled: false, UnitOutcomeTimeout: true, UnitOutcomeFailed: true, UnitOutcomePartial: true,
		UnitOutcomeSuperseded: false, UnitOutcomeUnknown: true,
	}
	for o, want := range must {
		if !o.Valid() || o.MustRecord() != want {
			t.Fatalf("%q: valid=%v must=%v, want valid and must=%v", o, o.Valid(), o.MustRecord(), want)
		}
	}
	for _, o := range []UnitOutcome{UnitOutcomeUnset, "interrupted", "COMPLETED"} {
		if o.Valid() {
			t.Fatalf("%q must not be valid", o)
		}
	}
	for _, e := range []EffectState{EffectNone, EffectObserved, EffectCommitted, EffectUnknown} {
		if !e.Valid() {
			t.Fatalf("%q must be valid", e)
		}
	}
	if EffectUnset.Valid() || EffectState("partial").Valid() {
		t.Fatal("unset and unnamed effect states must not be valid")
	}
}

func TestCauseFromTypedErrorCopiesTheChain(t *testing.T) {
	e := TypedError{Code: CodeRateLimited, Phase: PhaseProvider, Retryability: RetrySafeAfterBackoff, Message: "outer",
		UnderlyingCause: UnderlyingCause{Source: "anthropic", Type: "http_429", CauseChain: []string{"a", "b"}}}
	c := CauseFromTypedError(e)
	if c.Code != CodeRateLimited || c.Phase != PhaseProvider || c.Retryability != RetrySafeAfterBackoff ||
		c.Source != "anthropic" || c.Type != "http_429" || c.Detail != "outer" || len(c.Chain) != 2 {
		t.Fatalf("cause = %+v", c)
	}
	e.UnderlyingCause.CauseChain[0] = "changed"
	if c.Chain[0] != "a" {
		t.Fatal("the cause must not share the error's chain")
	}
	if c.IsZero() || !(Cause{}).IsZero() {
		t.Fatal("IsZero is wrong")
	}
}

// The underlying message is provider or tool text: it is never copied, only
// its size; the closed facts follow the contract's chain.
func TestCauseFromTypedErrorOmitsTheUnderlyingMessage(t *testing.T) {
	retry := int64(1500)
	c := CauseFromTypedError(TypedError{Code: CodeRateLimited, Message: "rate limited",
		UnderlyingCause: UnderlyingCause{Reason: "rate_limit", ProviderStatus: "429", ProviderRequestID: "req_synth_2",
			RetryAfterMS: &retry, Message: "SYNTH-PROVIDER-BODY", CauseChain: []string{"a"}}})
	want := []string{"a", "reason=rate_limit", "provider_status=429", "provider_request_id=req_synth_2",
		"retry_after_ms=1500", "underlying message omitted (19 bytes)"}
	if c.Detail != "rate limited" || len(c.Chain) != len(want) {
		t.Fatalf("cause = %+v", c)
	}
	for i := range want {
		if c.Chain[i] != want[i] {
			t.Fatalf("chain[%d] = %q, want %q", i, c.Chain[i], want[i])
		}
	}
	if (CauseFromTypedError(TypedError{Code: CodeRateLimited}).Chain) != nil {
		t.Fatal("an empty chain must stay nil")
	}
}
