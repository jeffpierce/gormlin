package usage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// unitStore is a store whose records land in buf at the given floor, with the
// load line cleared so a test sees only what it caused.
func unitStore(t *testing.T, floor slog.Level) (*Store, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: floor}))
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, log)
	buf.Reset()
	return s, &buf
}

func unitAttribution(id string) seam.UsageAttribution {
	return seam.UsageAttribution{AttemptID: seam.OpaqueID(id), OperationID: seam.OpaqueID("op-" + id), TraceID: seam.NewOpaqueID(),
		SelectedBinding: seam.BindingCoordinate{AccountID: "acct", VendorModelID: "gpt-6-luna"},
		Metadata:        seam.UsageBindingMetadata{VendorID: "openai", BillingLaneID: "api", IntendedClass: "metered-api"},
		AdmittedAt:      time.Now().UTC()}
}

func records(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range bytes.Split(bytes.TrimSpace(buf.Bytes()), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var r map[string]any
		if err := json.Unmarshal(line, &r); err != nil {
			t.Fatalf("record is not JSON: %v: %s", err, line)
		}
		out = append(out, r)
	}
	return out
}

func group(r map[string]any, key string) map[string]any {
	g, _ := r[key].(map[string]any)
	return g
}

// One provider attempt writes two canonical events, admission and settlement,
// and none of the per-step lines they replace: the settle event carries the
// timeline, the evidence and the ledger write.
func TestAttemptWritesOneAdmitAndOneSettleEvent(t *testing.T) {
	ctx := context.Background()
	s, buf := unitStore(t, slog.LevelInfo)
	a := unitAttribution("att-unit")
	if err := s.BeginAttempt(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkEffect(ctx, a.AttemptID, seam.UsageEffect{}); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkDispatched(ctx, a.AttemptID, time.Time{}); err != nil {
		t.Fatal(err)
	}
	in, out, total := int64(10), int64(5), int64(15)
	for i := 0; i < 2; i++ {
		o := seam.UsageObservation{Source: "test", Scope: "request_cumulative", Complete: i == 1,
			Counters: seam.UsageCounters{InputTokens: &in, OutputTokens: &out, TotalTokens: &total}}
		if err := s.Observe(ctx, a.AttemptID, o); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.FinishAttempt(ctx, a.AttemptID, seam.UsageAttemptResult{Outcome: "completed"}); err != nil {
		t.Fatal(err)
	}
	got := records(t, buf)
	if len(got) != 2 {
		t.Fatalf("want exactly the admit and settle events, got %d records:\n%s", len(got), buf)
	}
	admit, settle := got[0], got[1]
	for i, want := range []string{unitKindAdmit, unitKindSettle} {
		r := got[i]
		if r["msg"] != diag.UnitEventMessage || r[seam.KeyUnitKind] != want {
			t.Fatalf("record %d: want %s %s, got %v", i, diag.UnitEventMessage, want, r)
		}
		if r[seam.KeyOperationID] != string(a.OperationID) || r[seam.KeyTraceID] != string(a.TraceID) {
			t.Fatalf("record %d must carry the attempt's operation and trace ids: %v", i, r)
		}
		if r[seam.KeyOutcome] != "completed" || r[seam.KeyEffectState] != "committed" || r["level"] != "INFO" {
			t.Fatalf("record %d: want completed/committed at INFO, got %v", i, r)
		}
	}
	if f := group(admit, "fields"); f["attempt_id"] != string(a.AttemptID) || f["admission_held"] != false {
		t.Fatalf("admit fields: %v", f)
	}
	f := group(settle, "fields")
	if f["evidence_count"] != float64(2) || f["coverage"] != "complete" || f["cost_known"] != false ||
		f["dispatch_marked"] != true || f["total_tokens"] != float64(15) || f["ledger_path"] == "" {
		t.Fatalf("settle fields: %v", f)
	}
	stages := group(settle, "stage_ms")
	for _, name := range []string{"admitted_to_effect", "effect_to_dispatch", "dispatch_to_finish", "ledger_append"} {
		if _, ok := stages[name]; !ok {
			t.Fatalf("settle stage %s missing: %v", name, stages)
		}
	}
	if strings.Contains(buf.String(), `"receipt":true`) {
		t.Fatalf("no unit event carries the unread receipt flag:\n%s", buf)
	}
}

// At the default WARN floor a clean attempt and a routine refusal (the
// recovery fence) write nothing, while a duplicate admission (marked
// operator-actionable) and a settlement that failed are written with their
// causes, and the error the caller gets is unchanged.
func TestFailuresAreWrittenAtWarnFloor(t *testing.T) {
	ctx := context.Background()
	s, buf := unitStore(t, slog.LevelWarn)
	a := unitAttribution("att-warn")
	if err := s.BeginAttempt(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishAttempt(ctx, a.AttemptID, seam.UsageAttemptResult{Outcome: "cancelled", NoEffectQualified: true}); err != nil {
		t.Fatal(err)
	}
	fenced := errors.New("conversation is recovering")
	s.SetDispatchGuard(func(context.Context, seam.OpaqueID) error { return fenced })
	if err := s.BeginAttempt(ctx, unitAttribution("att-fenced")); !errors.Is(err, fenced) {
		t.Fatalf("the fence's error is returned unchanged: %v", err)
	}
	s.SetDispatchGuard(nil)
	if buf.Len() != 0 {
		t.Fatalf("a predictable admission, settlement and fence refusal follow the floor:\n%s", buf)
	}

	err := s.BeginAttempt(ctx, a)
	var admission *AdmissionError
	if !errors.As(err, &admission) || !admission.AttemptRetained() {
		t.Fatalf("a repeated admission is refused with the retained attempt: %v", err)
	}
	missing := s.FinishAttempt(ctx, "att-unknown", seam.UsageAttemptResult{Outcome: "completed"})
	if missing == nil || !strings.Contains(missing.Error(), "att-unknown") {
		t.Fatalf("settling an unknown attempt fails naming it: %v", missing)
	}
	got := records(t, buf)
	if len(got) != 2 {
		t.Fatalf("want the refusal and the failure, got %d:\n%s", len(got), buf)
	}
	refused, failed := got[0], got[1]
	if refused[seam.KeyUnitKind] != unitKindAdmit || refused[seam.KeyOutcome] != "refused" || refused["level"] != "WARN" || refused["operator_actionable"] != true ||
		refused[seam.KeyEffectState] != "none" || !strings.Contains(group(refused, "cause")["detail"].(string), "already exists") {
		t.Fatalf("refused admission: %v", refused)
	}
	if failed[seam.KeyUnitKind] != unitKindSettle || failed[seam.KeyOutcome] != "failed" || failed["level"] != "ERROR" ||
		failed[seam.KeyEffectState] != "unknown" || !strings.Contains(group(failed, "cause")["detail"].(string), "att-unknown") {
		t.Fatalf("failed settlement: %v", failed)
	}
}

// A settlement run inside the caller's unit is its child: it inherits the
// caller's trace and names the caller as parent.
func TestSettleUnitIsAChildOfTheCallersUnit(t *testing.T) {
	s, buf := unitStore(t, slog.LevelInfo)
	a := unitAttribution("att-child")
	if err := s.BeginAttempt(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	ctx, parent := diag.StartUnit(context.Background(), slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), diag.UnitSpec{Kind: "test.caller"})
	if err := s.FinishAttempt(ctx, a.AttemptID, seam.UsageAttemptResult{Outcome: "cancelled", NoEffectQualified: true}); err != nil {
		t.Fatal(err)
	}
	got := records(t, buf)
	if len(got) != 1 || got[0][seam.KeyTraceID] != parent.TraceID() || got[0][seam.KeyParentUnitID] != parent.UnitID() {
		t.Fatalf("settle must inherit the caller's trace and parent: %v", got)
	}
	if got[0]["trace_id_conflict"] != string(a.TraceID) {
		t.Fatalf("the attempt's own trace id is kept as the conflict: %v", got[0])
	}
	if got[0][seam.KeyEffectState] != "none" {
		t.Fatalf("a no-effect settlement writes no ledger line: %v", got[0])
	}
}
