package message

import (
	"bytes"
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Dot pass 2 finding 2: an owner whose adapter attempt ended without a
// failure event keeps its own true end. A provider refusal (an HTTP 401) is
// refused on both units, nothing is named and nothing pages.
func TestRefusedAdapterAttemptLeavesTheOwnerRefused(t *testing.T) {
	var logs bytes.Buffer
	log, ring := pagedLog(&logs)
	adapter := instrumented(log, func(_ context.Context, unit *diag.Unit, _ seam.StreamSink) (seam.DispatchOutcome, error) {
		started := true
		typed := seam.TypedError{Code: seam.CodeProviderRejected, Phase: seam.PhaseProvider, Retryability: seam.RetryAfterUserAction,
			UnderlyingCause: seam.UnderlyingCause{Source: "anthropic.messages", Type: "authentication_error", ProviderStatus: "401"}}
		unit.SetOutcome(seam.UnitOutcomeRefused)
		unit.SetEffect(seam.EffectObserved)
		unit.SetCause(provider.DurableCause(typed))
		return seam.DispatchOutcome{Started: &started, Failure: &typed,
			Evidence: []seam.Evidence{{Source: "anthropic.messages", ProviderStatus: "401"}}}, typed
	})
	runRetryLoopWith(t, context.Background(), adapter, log, &fakeSink{})
	owners, children := byKind(t, &logs, UnitKindProviderAttempt), byKind(t, &logs, "provider.fake.attempt")
	if len(owners) != 1 || len(children) != 1 || children[0]["outcome"] != "refused" {
		t.Fatalf("owners=%d children=%v; want one refused adapter attempt:\n%s", len(owners), children, logs.String())
	}
	if owners[0]["outcome"] != "refused" || owners[0]["cause_event_id"] != nil || owners[0]["cause"] == nil || pages(ring) != 0 {
		t.Fatalf("owner = %v, %d pages; want refused with its cause, nothing named or paged", owners[0], pages(ring))
	}
}

// An adapter attempt that returns no error and no completed reply wrote no
// failure event: the owner is the failure's record, failed with the missing
// terminal as its cause, and pages once.
func TestNoErrorWithoutAReplyFailsTheOwner(t *testing.T) {
	var logs bytes.Buffer
	log, ring := pagedLog(&logs)
	adapter := instrumented(log, func(_ context.Context, unit *diag.Unit, _ seam.StreamSink) (seam.DispatchOutcome, error) {
		unit.SetEffect(seam.EffectObserved)
		return seam.DispatchOutcome{}, nil
	})
	runRetryLoopWith(t, context.Background(), adapter, log, &fakeSink{})
	owners := byKind(t, &logs, UnitKindProviderAttempt)
	if len(owners) != 1 {
		t.Fatalf("owners = %d:\n%s", len(owners), logs.String())
	}
	cause, _ := owners[0]["cause"].(map[string]any)
	if owners[0]["outcome"] != "failed" || cause["type"] != "no_completed_terminal" || pages(ring) != 1 {
		t.Fatalf("owner = %v cause=%v, %d pages; want failed on the missing reply, one page:\n%s",
			owners[0]["outcome"], cause, pages(ring), logs.String())
	}
}
