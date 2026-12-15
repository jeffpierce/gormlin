package usage

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// An admission whose money pass is redone after its elapsed-time policy was
// measured writes only the final pass. Here the conversation owner reports a
// changed authorization on the first Finalize and the time rule is gone
// before the second pass, which finds no time rule: the event says
// not_configured and carries none of the first pass's limit, period or
// elapsed time, while the retry itself is still counted.
func TestAdmitEventCarriesOnlyTheFinalPolicyPass(t *testing.T) {
	now, ctx := time.Now().UTC(), context.Background()
	command, accepted := &seam.SendCommand{}, &seam.Accepted{}
	state := []byte("{}")
	cfg, route := compatCeilingLane(t, providerconfig.CompatSettings{HostKind: compatdialect.KindOpenRouter, PriceSource: compatdialect.PriceListing})
	var buf bytes.Buffer
	s := &Store{attempts: newBook(), log: slog.New(slog.NewJSONHandler(&buf, nil)), requirePolicy: true}
	s.SetPolicyConfigSource(func(context.Context, uint64) (config.Snapshot, error) {
		return config.Snapshot{Config: cfg, Revision: 7}, nil
	})
	listed := []seam.ProviderModel{{ID: "qwen3-8b", ListedPrice: &seam.ModelListedPrice{InputPerMillion: "1", OutputPerMillion: "2"}}}
	metadata, _, err := config.RouteModelRequestMetadata(cfg, route, listed, true)
	if err != nil {
		t.Fatal(err)
	}
	coordinate := &seam.RouteModelCoordinate{RouteModelIntent: route}
	b := coordinate.BindingProjection()
	a := seam.UsageAttribution{AttemptID: "att-pass", OperationID: "op-pass", TraceID: seam.NewOpaqueID(), AdmittedAt: now,
		ConfigRevision: seam.ConfigRevisionInt(7), RequestedBinding: b, SelectedBinding: b, SelectedRouteModel: coordinate,
		CredentialReferenceID: route.CredentialReference, CredentialGeneration: route.CredentialGeneration, Metadata: metadata}
	scope := seam.UsagePolicyScope(a)
	cfg.TimeLimits = []seam.TimeLimitRule{{PolicyID: "time-first-pass", Scope: scope, Enabled: true,
		LimitMilliseconds: 3_600_000, WindowStart: now.Add(-time.Hour), WindowEnd: now.Add(time.Hour)}}

	finalized := 0
	none := func(context.Context, seam.UsageAttemptView) error { return nil }
	if err := s.SetPolicyAdmissionAuthority(PolicyAdmissionAuthority{
		Preview: func(context.Context, seam.UsageAttribution, seam.PolicyParkPreparation) (*seam.PolicyAdmissionAuthorization, error) {
			return nil, nil
		},
		Prepare: func(context.Context, seam.UsageAttribution, seam.PolicyParkPreparation) (*seam.PolicyAdmissionAuthorization, error) {
			return nil, nil
		},
		Finalize: func(_ context.Context, _ seam.UsageAttemptView, p seam.PolicyParkPreparation) error {
			if p.Command != command || p.Accepted != accepted {
				t.Fatal("admission copied the borrowed turn before a hold was opened")
			}
			if len(p.Checkpoint.State) != len(state) || &p.Checkpoint.State[0] == &state[0] {
				t.Fatal("admission did not detach the checkpoint")
			}
			finalized++
			if finalized > 1 {
				return nil
			}
			cfg.TimeLimits = nil // the rule is removed before the recapture
			return seam.TypedError{Code: seam.CodeProtocolUnqualified, Message: "authorization changed",
				UnderlyingCause: seam.UnderlyingCause{Source: "conversation.journal", Type: "policy_admission_authorization_changed"}}
		},
		GuardEffect: none, ObserveDispatch: none,
	}); err != nil {
		t.Fatal(err)
	}
	p := seam.PolicyParkPreparation{Command: command, Accepted: accepted, Checkpoint: seam.PolicyParkCheckpoint{
		SchemaVersion: seam.PolicyParkCheckpointSchema, State: state, OperationID: a.OperationID, PendingAttemptID: a.AttemptID, Phase: "before_request"}}
	if err := s.BeginPreparedAttempt(ctx, a, p); err != nil {
		t.Fatalf("the recaptured admission is admitted: %v\n%s", err, &buf)
	}
	if finalized != 2 {
		t.Fatalf("want two passes, got %d Finalize calls", finalized)
	}
	if d := s.attempts.mustView(t, a.AttemptID).TimePolicyDecision; d == nil || d.Outcome != timePolicyNotConfigured {
		t.Fatalf("the retained decision is the final pass's: %+v", d)
	}
	var got []map[string]any
	for _, r := range records(t, &buf) {
		if r["msg"] == "unit.end" {
			got = append(got, r)
		}
	}
	if len(got) != 1 || got[0]["unit_kind"] != unitKindAdmit {
		t.Fatalf("want one admit event, got:\n%s", &buf)
	}
	f := group(got[0], "fields")
	if f["time_policy_outcome"] != timePolicyNotConfigured || f["time_policy_reason"] != "no_exact_time_rule" || f["time_policy_id"] != "" {
		t.Fatalf("the final time decision is recorded: %v", f)
	}
	for _, stale := range []string{"time_limit_ms", "time_period", "time_rule_intended_class", "time_elapsed_ms",
		"time_complete", "time_has_more", "time_period_start", "time_period_end", "time_qualified_intervals", "time_gap_count"} {
		if v, ok := f[stale]; ok {
			t.Fatalf("%s=%v is left from the first pass: %v", stale, v, f)
		}
	}
	if c := group(got[0], "counts"); c["authorization_recaptures"] != float64(1) || c["money_recaptures"] != float64(1) {
		t.Fatalf("the retry is still counted: %v", c)
	}
}

// Admission and settlement that end before their main work still name what
// the attempt already knew. A settlement that conflicts with the reserved
// effect keeps the effect, dispatch and destination on its event, writes no
// ledger line and leaves the attempt open.
func TestEarlyEndsKeepTheKnownEvidence(t *testing.T) {
	ctx := context.Background()
	s, buf := unitStore(t, slog.LevelInfo)
	incomplete := unitAttribution("att-no-vendor")
	incomplete.Metadata.VendorID = ""
	if err := s.BeginAttempt(ctx, incomplete); err == nil {
		t.Fatal("an attribution without its vendor is refused")
	}
	a := unitAttribution("att-conflicting-settle")
	if err := s.BeginAttempt(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkEffect(ctx, a.AttemptID, seam.UsageEffect{ObservedDestination: seam.DestinationRemote}); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkDispatched(ctx, a.AttemptID, time.Time{}); err != nil {
		t.Fatal(err)
	}
	conflict := s.FinishAttempt(ctx, a.AttemptID, seam.UsageAttemptResult{Outcome: "cancelled", NoEffectQualified: true})
	if conflict == nil || !strings.Contains(conflict.Error(), "conflicts with reserved effect") {
		t.Fatalf("a no-effect settlement of a reserved effect is refused: %v", conflict)
	}
	got := records(t, buf)
	if len(got) != 3 {
		t.Fatalf("want the failed admit, the admit and the refused settle, got %d:\n%s", len(got), buf)
	}
	early, settle := got[0], got[2]
	if early["outcome"] != "failed" || !strings.Contains(group(early, "cause")["detail"].(string), "vendor") {
		t.Fatalf("early admission: %v", early)
	}
	for _, r := range []map[string]any{early, settle} {
		f := group(r, "fields")
		if f["account_id"] != "acct" || f["billing_lane_id"] != "api" {
			t.Fatalf("an early end names its account and lane: %v", f)
		}
	}
	if f := group(settle, "fields"); f["vendor_model_id"] != "gpt-6-luna" {
		t.Fatalf("an early settlement end names its model: %v", f)
	}
	if settle["outcome"] != "failed" || !strings.Contains(group(settle, "cause")["detail"].(string), "reserved effect") {
		t.Fatalf("a conflicting settlement fails with its cause: %v", settle)
	}
	f := group(settle, "fields")
	if f["effect_marked"] != true || f["dispatch_marked"] != true || f["observed_destination"] != "remote" || f["attempt_outcome"] != "effect_attempted" {
		t.Fatalf("an early settlement end keeps the effect, dispatch and destination: %v", f)
	}
	stages := group(settle, "stage_ms")
	for _, name := range []string{"admitted_to_effect", "effect_to_dispatch"} {
		if _, ok := stages[name]; !ok {
			t.Fatalf("stage %s missing: %v", name, stages)
		}
	}
	if _, ok := stages["ledger_append"]; ok {
		t.Fatalf("a conflicting settlement does not reach the ledger: %v", stages)
	}
	if v := s.attempts.mustView(t, a.AttemptID); v.FinishedAt != nil {
		t.Fatalf("the attempt stays open: %+v", v)
	}
}

func (b *book) mustView(t *testing.T, id seam.OpaqueID) seam.UsageAttemptView {
	t.Helper()
	st, ok := b.get(id)
	if !ok {
		t.Fatalf("attempt %s is not in the book", id)
	}
	return st.view
}
