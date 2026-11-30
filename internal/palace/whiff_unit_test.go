package palace

// whiff_unit_test.go — the automatic whiff and each recall it asks write one
// unit event each, correlated: the recalls name the whiff as their parent, and
// no line is written per candidate or per segment.

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func unitEvents(f *whiffFixture, kind string) []whiffLogRecord {
	var out []whiffLogRecord
	for _, record := range f.logs.matching(nil, diag.UnitEventMessage) {
		if record.attrs["unit_kind"] == kind {
			out = append(out, record)
		}
	}
	return out
}

// TestWhiffRecallsAreChildrenOfTheWhiffUnit: the whiff is one unit with its
// own id, every segment's recall is a palace.recall unit at INFO naming it as
// parent, all of them share the caller's trace, and the whiff itself names the
// caller's unit as its parent.
func TestWhiffRecallsAreChildrenOfTheWhiffUnit(t *testing.T) {
	f := newWhiffFixture(t, []whiffFixtureMemory{
		{"compositor frame budget", "we raised compositor_frame_budget after the vsync stalls in the rendering pipeline"},
		{"rendering pipeline frame drops", "compositor_frame_budget decides when the rendering pipeline drops a frame"},
	}, 30)
	ctx, caller := diag.StartUnit(context.Background(), f.log, diag.UnitSpec{Kind: "test.caller",
		Module: seam.ModulePalaceToolFace, OperationID: "op-from-the-turn"})
	f.logs.reset()
	observation := f.pipeline(f.store, f.recall).Run(ctx,
		"why did we raise compositor_frame_budget for the rendering pipeline. Also the vsync stalls.", "")
	caller.End(nil)
	if len(observation.Payload.Hits) == 0 {
		t.Fatalf("no hits; decisions=%v", observation.Decisions)
	}

	whiff := whiffDoneLine(t, f)
	if whiff.attrs["parent_unit_id"] != caller.UnitID() || whiff.attrs["trace_id"] != caller.TraceID() ||
		whiff.attrs["operation_id"] != "op-from-the-turn" || whiff.attrs["unit_id"] == caller.UnitID() {
		t.Fatalf("whiff unit does not sit under its caller: %s", whiff)
	}
	if whiff.level != slog.LevelInfo || whiff.attrs["outcome"] != "completed" || whiff.attrs["effect_state"] != "observed" {
		t.Fatalf("healthy whiff = %s", whiff)
	}
	if whiff.attrs["counts.admission.admitted"] == "" || whiff.attrs["stage_ms.retrieve"] == "" || whiff.attrs["matched_terms"] == "" {
		t.Fatalf("whiff carries no admission counts, matched terms or stage timings: %s", whiff)
	}

	recalls := unitEvents(f, recallUnitKind)
	if len(recalls) == 0 || len(recalls) != observation.PromptSegments {
		t.Fatalf("recall unit events = %d, want one per segment (%d)", len(recalls), observation.PromptSegments)
	}
	segments := map[string]bool{}
	for _, recall := range recalls {
		if segments[recall.attrs["segment"]] || recall.attrs["segment_kind"] == "" {
			t.Fatalf("recall unit does not name its own segment: %s", recall)
		}
		segments[recall.attrs["segment"]] = true
		if recall.attrs["parent_unit_id"] != whiff.attrs["unit_id"] || recall.attrs["trace_id"] != caller.TraceID() {
			t.Fatalf("recall unit is not the whiff's child: %s", recall)
		}
		if recall.level != slog.LevelInfo || recall.attrs["outcome"] != "completed" || recall.attrs["call"] != "views" ||
			recall.attrs["effect_state"] != "observed" || recall.attrs["counts.gate.accepted"] == "" {
			t.Fatalf("recall unit = %s", recall)
		}
	}

	t.Logf("whiff: %s\nfirst recall: %s", whiff, recalls[0])
	for _, record := range f.logs.matching(nil, "") {
		switch record.msg {
		case "whiff_admission", "whiff_admission_log_capped", "whiff_retrieval", "whiff done",
			"recall_gate", "recall_done", "recall_admit":
			t.Fatalf("a line the unit events replace was still written: %s", record)
		}
	}
}

func TestIneligibleWhiffUnitCarriesEligibilityReason(t *testing.T) {
	f := newWhiffFixture(t, nil, 5)
	f.logs.reset()
	f.pipeline(f.store, f.recall).Run(context.Background(), "Hello there!", "")
	whiff := whiffDoneLine(t, f)
	if whiff.attrs["ineligible"] != string(WhiffReasonPromptIneligible) || whiff.attrs["whiff_outcome"] != "ineligible" {
		t.Fatalf("ineligible whiff = %s", whiff)
	}
	for _, record := range f.logs.matching(nil, "whiff_admit") {
		t.Fatalf("legacy eligibility debug duplicate remains: %v", record)
	}
}

// TestRecallUnitOutcomes: a refusal is INFO with no effect, a completed call
// is INFO with the page observed, and a failure keeps its typed cause at
// ERROR.
func TestRecallUnitOutcomes(t *testing.T) {
	f := newWhiffFixture(t, []whiffFixtureMemory{{"orchard irrigation", "drip valves and the pump schedule"}}, 5)
	ctx := context.Background()

	f.logs.reset()
	if _, err := f.recall.RecallSingle(ctx, seam.PalaceRecallSingleRequest{Database: "not/a/name",
		RecallOptions: seam.RecallOptions{Query: "orchard"}}); err == nil {
		t.Fatal("an invalid database was not refused")
	}
	refused := unitEvents(f, recallUnitKind)
	if len(refused) != 1 || refused[0].level != slog.LevelInfo || refused[0].attrs["outcome"] != "refused" ||
		refused[0].attrs["effect_state"] != "none" || refused[0].attrs["refusal"] != "recall_database_invalid" ||
		refused[0].attrs["cause.type"] != "recall_database_invalid" {
		t.Fatalf("refused recall = %v", refused)
	}

	f.logs.reset()
	page, err := f.recall.RecallSingle(ctx, seam.PalaceRecallSingleRequest{Database: "main",
		RecallOptions: seam.RecallOptions{Query: "orchard irrigation drip valves", AuthorityIntent: "sideways"}})
	if err != nil || page.Count == 0 {
		t.Fatalf("recall: count=%d err=%v", page.Count, err)
	}
	done := unitEvents(f, recallUnitKind)
	if len(done) != 1 || done[0].level != slog.LevelInfo || done[0].attrs["outcome"] != "completed" ||
		done[0].attrs["effect_state"] != "observed" || done[0].attrs["call"] != "single" ||
		done[0].attrs["embedding"] != "embedded" || done[0].attrs["intent_defaulted"] == "" ||
		done[0].attrs["parent_unit_id"] != "" {
		t.Fatalf("completed recall = %v", done)
	}
	for _, record := range f.logs.matching(nil, "") {
		if record.level >= slog.LevelWarn {
			t.Fatalf("a completed recall with a defaulted intent warned: %s", record)
		}
	}

	f.logs.reset()
	broken := NewRecallService(nil, nil, nil, nil, f.log)
	if _, err := broken.RecallSingle(ctx, seam.PalaceRecallSingleRequest{Database: "main",
		RecallOptions: seam.RecallOptions{Query: "orchard"}}); err == nil {
		t.Fatal("a recall with no projection source did not fail")
	}
	failed := unitEvents(f, recallUnitKind)
	if len(failed) != 1 || failed[0].level != slog.LevelError || failed[0].attrs["outcome"] != "failed" ||
		failed[0].attrs["cause.type"] != CauseProjectionUnavailable || failed[0].attrs["failed_at"] != CauseProjectionUnavailable {
		t.Fatalf("failed recall = %v", failed)
	}
}

// TestEmbedErrorAttrsRedactBeforeBounding: an untyped embedding error is
// named by its text, and the credential in it is redacted before the text is
// cut, so no fragment of the key survives the bound.
func TestEmbedErrorAttrsRedactBeforeBounding(t *testing.T) {
	secret := "sk-ant-api03-" + strings.Repeat("Z", 80)
	err := errors.New(strings.Repeat("x", 240) + " Authorization: Bearer " + secret)
	attrs := embedErrorAttrs(err)
	text, _ := attrs[1].(string)
	if attrs[0] != "error" || len(text) > 256 || strings.Contains(text, "ZZZZ") || strings.Contains(text, "sk-ant") {
		t.Fatalf("embedErrorAttrs = %v", attrs)
	}
	typed := embedErrorAttrs(projectionUnavailable("gone", CauseProjectionUnavailable))
	if typed[0] != "error_code" || typed[3] != CauseProjectionUnavailable {
		t.Fatalf("typed embedErrorAttrs = %v", typed)
	}
}
