package conversation

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type inboxHandoffUsage []seam.UsageAttemptView

func (f inboxHandoffUsage) AttemptsByID(context.Context, []seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	return append([]seam.UsageAttemptView(nil), f...), nil
}

func (f inboxHandoffUsage) AttemptsByOperation(context.Context, seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	return append([]seam.UsageAttemptView(nil), f...), nil
}

func TestRecoverInboxRequiresPositiveEvidenceForExactAttempt(t *testing.T) {
	for _, tc := range []struct {
		name            string
		bound, complete bool
		want            seam.InboxState
	}{
		{"pre_send_marker_only", true, false, seam.InboxStateFailed},
		{"exact_completed_attempt", true, true, seam.InboxStateDelivered},
		{"unbound_later_input", false, true, seam.InboxStateFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			s, target, items := claimFixture(t)
			op, attempt := seam.NewOpaqueID(), seam.NewOpaqueID()
			at := time.Now().UTC()
			v := seam.UsageAttemptView{Attribution: seam.UsageAttribution{OperationID: op, AttemptID: attempt},
				EffectAt: &at, DispatchedAt: &at}
			if tc.complete {
				v.Outcome, v.FinishedAt = string(seam.OutcomeCompleted), &at
			}
			usageSource.mu.Lock()
			old := usageSource.source
			usageSource.source = inboxHandoffUsage{v}
			usageSource.mu.Unlock()
			t.Cleanup(func() { s.SetUsageAttemptSource(old) })

			// Start from the retained owner and inbox state that recovery
			// observes after the in-flight sender has gone.
			f := s.flight()
			id := items[0].ItemID
			f.mu.Lock()
			f.inbox[id].item.State = seam.InboxStatePreparing
			f.inbox[id].item.OperationID = op
			if tc.bound {
				f.inbox[id].attempt = attempt
			}
			f.mu.Unlock()
			if err := s.RecoverInbox(ctx, target.ConversationID, nil); err != nil {
				t.Fatal(err)
			}
			f.mu.Lock()
			got := f.inbox[id].item
			f.mu.Unlock()
			if got.State != tc.want || (tc.want == seam.InboxStateFailed && got.Cause != "provider_handoff_unconfirmed") {
				t.Fatalf("recovered state=%s cause=%s; want %s without claiming delivery or replaying uncertainty", got.State, got.Cause, tc.want)
			}
		})
	}
}
