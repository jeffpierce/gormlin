package dagcontrol

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// settleOne ends one synthetic dag.control unit through settleControl and
// returns the record the logger wrote.
func settleOne(t *testing.T, out seam.DAGMutation, err error, stopping bool, d stopDelivery) string {
	t.Helper()
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	func() {
		_, unit := diag.StartUnit(context.Background(), log, diag.UnitSpec{Kind: unitDAGControl, Module: seam.ModuleDAG})
		defer unit.End(&err)
		settleControl(unit, out, err, stopping, d)
	}()
	line := strings.TrimSpace(buf.String())
	if strings.Count(line, "\n") != 0 {
		t.Fatalf("want one record, got:\n%s", line)
	}
	t.Logf("emitted: %s", line)
	return line
}

func requireFields(t *testing.T, line string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(line, w) {
			t.Fatalf("event lacks %q: %s", w, line)
		}
	}
}

// A fence that was not saved is partial only when this call asked a child to
// stop; a repeat the store answered with an already_* disposition is never a
// new commit.
func TestControlKeepsDeliveryAndFenceApart(t *testing.T) {
	saveErr := errors.New("synthetic fence save failure")
	for _, path := range []string{stopPathStartupFence, stopPathNoChildTarget} {
		line := settleOne(t, seam.DAGMutation{}, saveErr, true, stopDelivery{path: path})
		requireFields(t, line, "outcome=failed", "effect_state=unknown", "child_delivery=none", "fence=not_saved", "remedy=")
		if strings.Contains(line, "outcome=partial") {
			t.Fatalf("%s claimed partial delivery: %s", path, line)
		}
	}
	line := settleOne(t, seam.DAGMutation{}, saveErr, true, stopDelivery{path: stopPathActFirst, started: 2})
	requireFields(t, line, "outcome=partial", "effect_state=unknown", "child_delivery=requested", "fence=not_saved")
	line = settleOne(t, seam.DAGMutation{}, saveErr, true, stopDelivery{path: stopPathActFirst})
	requireFields(t, line, "outcome=failed", "child_delivery=already_in_flight", "fence=not_saved")

	// A typed refusal of the fence after this call asked children to stop is partial, not refused/none.
	conflict := seam.TypedError{Code: seam.CodeDAGConflict, Message: "synthetic fence conflict"}
	line = settleOne(t, seam.DAGMutation{}, conflict, true, stopDelivery{path: stopPathActFirst, started: 1})
	requireFields(t, line, "outcome=partial", "effect_state=unknown", "child_delivery=requested", "fence=not_saved",
		"refused_by=store", "remedy=", "cause.code="+string(seam.CodeDAGConflict))
	// The same refusal before any child was asked stays refused with no effect.
	line = settleOne(t, seam.DAGMutation{}, conflict, true, stopDelivery{path: stopPathNoChildTarget})
	requireFields(t, line, "outcome=refused", "effect_state=none", "child_delivery=none", "fence=not_saved")

	for disposition, fence := range map[string]string{"already_terminal": "not_written", "already_stopping": "already_recorded", "already_cancelling": "already_recorded"} {
		line = settleOne(t, seam.DAGMutation{Disposition: disposition}, nil, true, stopDelivery{path: stopPathNoChildTarget})
		requireFields(t, line, "outcome=noop", "effect_state=none", "fence="+fence, "disposition="+disposition)
	}
	line = settleOne(t, seam.DAGMutation{Disposition: "already_stopping"}, nil, true, stopDelivery{path: stopPathActFirst, started: 1})
	requireFields(t, line, "outcome=completed", "effect_state=observed", "child_delivery=requested", "fence=already_recorded")
	line = settleOne(t, seam.DAGMutation{Disposition: "cancel_requested"}, nil, true, stopDelivery{path: stopPathActFirst, started: 1})
	requireFields(t, line, "outcome=completed", "effect_state=committed", "fence=saved")
	line = settleOne(t, seam.DAGMutation{Disposition: "retried"}, nil, false, stopDelivery{})
	requireFields(t, line, "outcome=completed", "effect_state=committed")
	if strings.Contains(line, "child_delivery") || strings.Contains(line, "fence=") {
		t.Fatalf("a retry wrote stop fields: %s", line)
	}
}

// A write the store attempted and could not read back is held under
// run_write_unconfirmed, joined with its cause. It is never refused with no
// effect: stop, other controls and create all end unknown with the write
// marked unconfirmed. A plain hold is still a refusal.
func TestUnconfirmedStoreWriteIsNeverRefused(t *testing.T) {
	unconfirmed := fmt.Errorf("record stop: %w", errors.Join(
		seam.TypedError{Code: seam.CodeDAGHeld, Message: "synthetic unconfirmed write", UnderlyingCause: seam.UnderlyingCause{Source: "internal/dag", Type: "run_write_unconfirmed"}},
		errors.New("synthetic read-back failure")))
	for _, tc := range []struct {
		name     string
		stopping bool
		d        stopDelivery
	}{{"stop_no_child", true, stopDelivery{path: stopPathNoChildTarget}}, {"retry", false, stopDelivery{}}} {
		line := settleOne(t, seam.DAGMutation{}, unconfirmed, tc.stopping, tc.d)
		requireFields(t, line, "outcome=unknown", "effect_state=unknown", "store_write=unconfirmed", "cause.code="+string(seam.CodeDAGHeld))
		if tc.stopping {
			requireFields(t, line, "query the run before repeating", "fence=unconfirmed")
		}
	}
	line := settleOne(t, seam.DAGMutation{}, unconfirmed, true, stopDelivery{path: stopPathActFirst, started: 2})
	requireFields(t, line, "outcome=partial", "effect_state=unknown", "store_write=unconfirmed", "child_delivery=requested", "fence=unconfirmed", "remedy=")
	if strings.Contains(line, "refused_by") || strings.Contains(line, "fence=not_saved") {
		t.Fatalf("an unconfirmed write was named a refusal: %s", line)
	}

	// CreateDAG reaches the same classifier through settleFailed.
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	func() {
		err := error(unconfirmed)
		_, unit := diag.StartUnit(context.Background(), log, diag.UnitSpec{Kind: unitDAGCreate, Module: seam.ModuleDAG})
		defer unit.End(&err)
		settleFailed(unit, err, seam.EffectUnknown)
	}()
	t.Logf("emitted: %s", strings.TrimSpace(buf.String()))
	requireFields(t, buf.String(), "unit_kind=dag.create", "outcome=unknown", "effect_state=unknown", "store_write=unconfirmed")

	plainHeld := seam.TypedError{Code: seam.CodeDAGHeld, Message: "synthetic hold", UnderlyingCause: seam.UnderlyingCause{Source: "internal/dag", Type: "run_busy"}}
	line = settleOne(t, seam.DAGMutation{}, plainHeld, false, stopDelivery{})
	requireFields(t, line, "outcome=refused", "effect_state=none")
}

// A Stop whose act-first wait ran out still saves its fence and ends
// completed; through the boot wiring (one diag handler over the retained file
// and the Recent problems ring) at the default floor its event is in the file,
// at INFO with durable=true and the wait, and not in the ring.
func TestSlowStopReachesTheDurableLogOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "diag.jsonl")
	sink, err := diag.NewRetainedFileSink(path, "json", diag.DefaultLogFileMaxBytes, diag.DefaultLogRetentionBudgetBytes, diag.DefaultLogRetentionAge)
	if err != nil {
		t.Fatal(err)
	}
	ring := diag.NewRing()
	log := slog.New(diag.New(sink, diag.NewRingHandler(ring))).With("module", "conversation", "component", "dag")
	func() {
		var err error
		_, unit := diag.StartUnit(context.Background(), log, diag.UnitSpec{Kind: unitDAGControl, Module: seam.ModuleDAG})
		defer unit.End(&err)
		unit.Set("stop_path", stopPathActFirst)
		noteActFirstWaitExceeded(unit)
		settleControl(unit, seam.DAGMutation{Disposition: "cancel_requested"}, nil, true, stopDelivery{path: stopPathActFirst, started: 3})
	}()
	if err := sink.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	file := strings.TrimSpace(string(data))
	t.Logf("retained file: %s", file)
	requireFields(t, file, `"msg":"unit.end"`, `"level":"INFO"`, `"durable":true`, `"act_first_wait_exceeded_ms":1500`, `"outcome":"completed"`, `"fence":"saved"`)
	entries, _, _, _, _ := ring.Snapshot(0, 100)
	if len(entries) != 0 {
		t.Fatalf("a slow but successful stop reached Recent problems: %+v", entries)
	}
}

// A stop the closing Service did not start is named deferred, with its count
// and why, on the control's own event; the sweep at the next start delivers it
// only when the fence is durable, so the effect line is not claimed otherwise.
func TestDeferredStopsFollowTheFence(t *testing.T) {
	d := stopDelivery{path: stopPathActFirst, deferred: 1}
	line := settleOne(t, seam.DAGMutation{Disposition: "cancel_requested"}, nil, true, d)
	requireFields(t, line, "level=INFO", "child_delivery=deferred", "fence=saved", "stops_deferred=1", "deferred_by=service_closing", "deferred_effect=")
	line = settleOne(t, seam.DAGMutation{Disposition: "already_cancelling"}, nil, true, d)
	requireFields(t, line, "child_delivery=deferred", "fence=already_recorded", "stops_deferred=1", "deferred_effect=")
	for _, out := range []struct {
		m   seam.DAGMutation
		err error
	}{{seam.DAGMutation{Disposition: "already_terminal"}, nil}, {seam.DAGMutation{}, errors.New("synthetic fence save failure")}} {
		line = settleOne(t, out.m, out.err, true, d)
		requireFields(t, line, "child_delivery=deferred", "stops_deferred=1", "deferred_by=service_closing")
		if strings.Contains(line, "deferred_effect=") {
			t.Fatalf("no durable fence, yet the sweep is promised: %s", line)
		}
	}
	// Started and deferred stops in one call: the call did ask a child, and the rest are counted.
	line = settleOne(t, seam.DAGMutation{Disposition: "cancel_requested"}, nil, true, stopDelivery{path: stopPathActFirst, started: 1, deferred: 1})
	requireFields(t, line, "child_delivery=requested", "stops_deferred=1")
}

// Dot's pass-2 repro: an attempt in transient retry wait is cancelled by the
// store itself (disposition cancelled, dag/control.go), which saves the cancel
// but queues no child delivery. The receipt must not promise a delivery the
// startup sweep has nothing to make.
func TestDeferredStopOnASettledCancelPromisesNoDelivery(t *testing.T) {
	d := stopDelivery{path: stopPathActFirst, deferred: 1}
	line := settleOne(t, seam.DAGMutation{Disposition: "cancelled"}, nil, true, d)
	requireFields(t, line, "level=INFO", "child_delivery=deferred", "fence=saved", "stops_deferred=1", "deferred_by=service_closing")
	if strings.Contains(line, "delivered by the sweep") {
		t.Fatalf("store queued no delivery, yet the receipt promises one: %s", line)
	}
	requireFields(t, line, `deferred_effect="the startup sweep retries any cancellation still pending"`)
}
