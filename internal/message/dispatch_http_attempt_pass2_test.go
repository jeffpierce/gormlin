package message

import (
	"bytes"
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Dot pass 2 finding 2 and pass 3 finding 2: an owner whose adapter attempt
// ended without a failure event keeps its own true end. A provider refusal
// (an HTTP 401, or Anthropic's 413 for a request too large) is refused on
// both units: the owner carries its outcome itself, nothing is named and
// nothing pages.
func TestRefusedAdapterAttemptLeavesTheOwnerRefused(t *testing.T) {
	for _, c := range []struct {
		status, kind string
		retry        seam.Retryability
	}{{"401", "authentication_error", seam.RetryAfterUserAction}, {"413", "request_too_large", seam.RetryNever}} {
		var logs bytes.Buffer
		log, ring := pagedLog(&logs)
		adapter := instrumented(log, func(_ context.Context, unit *diag.Unit, _ seam.StreamSink) (seam.DispatchOutcome, error) {
			started := true
			typed := seam.TypedError{Code: seam.CodeProviderRejected, Phase: seam.PhaseProvider, Retryability: c.retry,
				UnderlyingCause: seam.UnderlyingCause{Source: "anthropic.messages", Type: c.kind, ProviderStatus: c.status}}
			unit.SetOutcome(seam.UnitOutcomeRefused)
			unit.SetEffect(seam.EffectObserved)
			unit.SetCause(provider.DurableCause(typed))
			return seam.DispatchOutcome{Started: &started, Failure: &typed,
				Evidence: []seam.Evidence{{Source: "anthropic.messages", ProviderStatus: c.status}}}, typed
		})
		runRetryLoopWith(t, context.Background(), adapter, log, &fakeSink{})
		owners, children := byKind(t, &logs, UnitKindProviderAttempt), byKind(t, &logs, "provider.fake.attempt")
		if len(owners) != 1 || len(children) != 1 || children[0]["outcome"] != "refused" {
			t.Fatalf("%s: owners=%d children=%v; want one refused adapter attempt:\n%s", c.status, len(owners), children, logs.String())
		}
		cause, _ := owners[0]["cause"].(map[string]any)
		if owners[0]["outcome"] != "refused" || owners[0]["level"] != "INFO" || owners[0]["cause_event_id"] != nil ||
			cause["type"] != c.kind || pages(ring) != 0 {
			t.Fatalf("%s: owner = %v, %d pages; want refused with its cause, nothing named or paged", c.status, owners[0], pages(ring))
		}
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
