package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/subscriptioncomparison"
)

type failingChargeAuthority struct{ err error }

func (a failingChargeAuthority) RecordCharge(context.Context, seam.SubscriptionChargeRecordRequest) (seam.SubscriptionChargeEvidence, error) {
	return seam.SubscriptionChargeEvidence{}, a.err
}
func (failingChargeAuthority) ReadChargeHistory(context.Context, seam.SubscriptionChargeHistoryRequest) (seam.SubscriptionChargeHistoryReply, error) {
	return seam.SubscriptionChargeHistoryReply{}, nil
}
func (failingChargeAuthority) ComparePeriod(context.Context, seam.SubscriptionPeriodCompareRequest) (seam.SubscriptionPeriodComparisonReply, error) {
	return seam.SubscriptionPeriodComparisonReply{}, nil
}

func recordChargeRefusal(t *testing.T, err error) errorPayload {
	t.Helper()
	deps := Deps{
		Endpoint:               &seam.SurfaceEndpoint{EndpointID: "endpoint-1", PrincipalID: "principal-1", HostID: "host-1"},
		Lanes:                  NewLanes(nil),
		SubscriptionComparison: failingChargeAuthority{err: err},
	}
	page := &fakePageChannel{}
	Attach(page, deps)
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	body, marshalErr := json.Marshal(map[string]any{
		"schema_version": seam.SchemaSubscriptionChargeRecord, "correlation_id": "corr-charge",
		"payload": map[string]any{"account_id": "acct", "vendor_id": seam.ProviderVendorOpenAI,
			"period_start": start, "period_end": start.AddDate(0, 1, 0), "command_id": "cmd-1",
			"amount": "20", "currency": "USD", "evidence_source": "statement"},
	})
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}
	page.invoke(string(KindCommand), body)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if posts := page.snapshot(); len(posts) > 0 {
			payload, ok := posts[0].payload.(errorPayload)
			if !ok {
				t.Fatalf("posted payload %T is not a bridge error reply", posts[0].payload)
			}
			return payload
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("no reply posted for the charge command")
	return errorPayload{}
}

// The page decides whether a refused charge keeps its command ID from a typed
// field of the reply, never from the sentence.
func TestChargeRefusalReplyCarriesTheTypedOutcome(t *testing.T) {
	for _, probe := range []struct {
		name    string
		err     error
		outcome string
		message string
	}{
		{"definite non-lock", &subscriptioncomparison.UsageLogRefusalError{Cause: errors.New("open usage file: disk went away")},
			subscriptioncomparison.OutcomeNotSaved, "Not saved: "},
		{"uncertain", &subscriptioncomparison.UsageLogRefusalError{Cause: errors.New("access denied"), MayHaveLanded: true},
			subscriptioncomparison.OutcomeUncertain, "Could not confirm saved: "},
		{"wrapped uncertain", errors.Join(errors.New("outer"), &subscriptioncomparison.UsageLogRefusalError{Cause: errors.New("sync"), MayHaveLanded: true}),
			subscriptioncomparison.OutcomeUncertain, "Could not confirm saved: "},
		{"invalid correction target", subscriptioncomparison.ErrInvalidRevision, subscriptioncomparison.OutcomeNotSaved, "Not saved: "},
		{"untyped failure", errors.New("something else"), "", "Subscription period evidence could not be read or recorded."},
	} {
		t.Run(probe.name, func(t *testing.T) {
			reply := recordChargeRefusal(t, probe.err)
			if reply.Payload.CauseDetail != probe.outcome {
				t.Fatalf("cause_detail=%q, want %q", reply.Payload.CauseDetail, probe.outcome)
			}
			if len(reply.Payload.Message) < len(probe.message) || reply.Payload.Message[:len(probe.message)] != probe.message {
				t.Fatalf("message=%q, want prefix %q", reply.Payload.Message, probe.message)
			}
		})
	}
}
