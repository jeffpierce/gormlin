package message

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func nativePressureFixture() (*dispatchJob, seam.DispatchRequest, seam.ContextWindowMeasurement) {
	choice := &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{
		VendorModelID: "native-fixture-model", ExecutionMode: seam.ExecutionModeNativeAgent,
		ObservationID: "current-inventory"}}
	job := &dispatchJob{op: &opState{operationID: "pressure-operation"}}
	job.cmd.ConversationID = "pressure-conversation"
	job.op.generalSettings.ContextCompaction = seam.ContextCompactionSettings{
		BlorpReserveTokens: 48000, WindowMarginFraction: .1, WarnAt: .09, HardAt: .1}
	prior := seam.ContinuationDecision{Mode: seam.ContinuationResume, SourceHead: "source-head",
		SourceGeneration: 2, SourceReceipt: "source-receipt",
		Session: &seam.ProviderSession{ProviderSessionID: "native-thread", ProviderTurnID: "source-turn"}}
	req := seam.DispatchRequest{Binding: choice.BindingProjection(), RouteModel: choice,
		Command: job.cmd, MaxTokens: 65536, Continuation: &seam.ContinuationControl{Decision: prior}}
	used, window := int64(56500), int64(475000)
	at := time.Now().UTC()
	measurement := seam.ContextWindowMeasurement{Status: "observed", Reason: "last_native_turn_historical",
		MeasurementSource: seam.ContextMeasurementNativeProvider, ConversationID: job.cmd.ConversationID,
		ModelID: choice.VendorModelID, AttemptID: "prior-attempt", ProviderObservationID: "native-usage-event",
		InputTokens: &used, WindowTokens: &window, ObservedAt: &at,
		ProviderSessionID: "native-thread", ProviderTurnID: "source-turn", ObservationID: "older-inventory"}
	return job, req, measurement
}

func pressureAuthority(measurement seam.ContextWindowMeasurement) *Authority {
	return &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		readContextWindow: func(context.Context, seam.OpaqueID, seam.BindingCoordinate,
			*seam.RouteModelCoordinate) seam.ContextWindowMeasurement {
			return measurement
		}}
}

// Retained operator operation3875bbef... crossed this budget but never reached
// the native compactor. Keep the native dispatch join, not only the arithmetic.
func TestNativeAutomaticPressureEntersCompactorWithoutManualFlag(t *testing.T) {
	job, req, measurement := nativePressureFixture()
	a := pressureAuthority(measurement)
	a.nativeContextCheckpoints = &nativeCompactionNoCheckpoint{}
	a.toolRegistry = tools.NewRegistry()
	a.readModelWindow = func(context.Context, seam.RouteModelCoordinate) (*seam.UsageModelWindow, string) {
		t.Fatal("native pressure must not replace provider usage with an inventory limit")
		return nil, "model_input_limit_unavailable"
	}
	var diagnostics bytes.Buffer
	a.log = slog.New(slog.NewTextHandler(&diagnostics, nil))
	// An explicit remote qualification fallback still uses the existing import
	// path; it must not be reported as a confirmed compaction.
	imported := req.Continuation.Decision
	imported.Mode, imported.Session = seam.ContinuationImport, nil
	var captured seam.DispatchRequest
	_, err := a.prepareProviderContext(context.Background(), job,
		nativeCompactionDecisionAdapter{capture: &captured,
			result: seam.NativeContextCompactionResult{Decision: imported}}, req)
	if err != nil {
		t.Fatal(err)
	}
	if captured.HostTools == nil || job.op.forceContextSummary {
		t.Fatal("automatic pressure did not reach native preparation independently of the manual flag")
	}
	if !strings.Contains(diagnostics.String(), "trigger=auto-threshold") ||
		!strings.Contains(diagnostics.String(), "usable_tokens=379500") ||
		!strings.Contains(diagnostics.String(), "provider_observation_id=native-usage-event") {
		t.Fatalf("automatic decision lost its measured source or accepted budget: %s", diagnostics.String())
	}
}

func TestNativePressureUsesCurrentBudgetAndStrictThreshold(t *testing.T) {
	for _, test := range []struct {
		name string
		used int64
		hard float64
		want bool
	}{
		{"exact boundary", 37950, .1, false},
		{"above boundary", 37951, .1, true},
		{"ordinary default threshold", 56500, 1, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			job, req, m := nativePressureFixture()
			m.InputTokens = &test.used
			job.op.generalSettings.ContextCompaction.HardAt = test.hard
			// The preceding request's configured window is not this admission's budget.
			oldHint := int64(1000)
			m.ConfiguredWindowTokens = &oldHint
			out := pressureAuthority(m).nativeContextPressure(context.Background(), job, req, false)
			if (out.trigger == "auto-threshold") != test.want || out.budget.UsableTokens != 379500 {
				t.Fatalf("unexpected native pressure decision: %+v", out)
			}
		})
	}
	job, req, m := nativePressureFixture()
	hint := int64(200000)
	req.RequestSettings = &seam.ModelRequestSettings{ContextWindowTokens: &hint}
	out := pressureAuthority(m).nativeContextPressure(context.Background(), job, req, false)
	if out.budget.InputWindowTokens != hint || out.budget.UsableTokens != 132000 {
		t.Fatalf("current configured window was not applied independently: %+v", out.budget)
	}
}

func TestNativePressureUnknownOrDifferentSourceDoesNotRequestCompaction(t *testing.T) {
	for _, change := range []struct {
		name string
		edit func(*seam.ContextWindowMeasurement)
	}{
		{"unknown usage", func(m *seam.ContextWindowMeasurement) { m.Status = "unavailable" }},
		{"other conversation", func(m *seam.ContextWindowMeasurement) { m.ConversationID = "other" }},
		{"other model", func(m *seam.ContextWindowMeasurement) { m.ModelID = "other" }},
		{"other thread", func(m *seam.ContextWindowMeasurement) { m.ProviderSessionID = "other" }},
		{"other turn", func(m *seam.ContextWindowMeasurement) { m.ProviderTurnID = "other" }},
		{"missing window", func(m *seam.ContextWindowMeasurement) { m.WindowTokens = nil }},
		{"missing event", func(m *seam.ContextWindowMeasurement) { m.ProviderObservationID = "" }},
		{"inventory evidence", func(m *seam.ContextWindowMeasurement) { m.MeasurementSource = "route_inventory" }},
	} {
		t.Run(change.name, func(t *testing.T) {
			job, req, m := nativePressureFixture()
			change.edit(&m)
			out := pressureAuthority(m).nativeContextPressure(context.Background(), job, req, false)
			if out.trigger != "" {
				t.Fatalf("unqualified evidence requested native compaction: %+v", out)
			}
		})
	}
}

func TestNativeCheckpointCoversExactTurnsRatherThanArrivalTimeOrCount(t *testing.T) {
	_, _, m := nativePressureFixture()
	checkpoint := seam.NativeContextCheckpoint{SourceSession: seam.ProviderSession{
		ProviderSessionID: m.ProviderSessionID, ProviderTurnID: m.ProviderTurnID},
		Observation: seam.NativeContextCompactionObservation{Session: seam.ProviderSession{
			ProviderSessionID: m.ProviderSessionID, ProviderTurnID: "compaction-turn"}}}
	late := time.Now().Add(time.Hour)
	m.ObservedAt = &late
	if !nativeMeasurementCovered(m, checkpoint) {
		t.Fatal("late unchanged pre-compaction observation was treated as new pressure")
	}
	m.ProviderTurnID = "new-completed-turn"
	if nativeMeasurementCovered(m, checkpoint) {
		t.Fatal("a new completed turn with the same input count was incorrectly suppressed")
	}
}
