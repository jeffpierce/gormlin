package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Restart recovery settles a job whose stored flag is false with an inferred
// unconfirmed container outcome (jobcontrol/recovery.go). The event says what
// the settlement acted on: the WARN and the field agree.
func TestRecoverySettlementCarriesEffectiveUnconfirmed(t *testing.T) {
	s, logs, target := terminalRig(t, slog.LevelWarn, false)
	if _, err := s.Settle(context.Background(), target, terminalOwner, seam.JobSettlement{
		Outcome: seam.JobInterrupted, ReasonCode: "previous_owner_confirmed_dead", Exit: exitWith(0),
		ExternalOutcomeUnconfirmed: true}); err != nil {
		t.Fatal(err)
	}
	_, units := logs.records(t)
	if len(units) != 1 || units[0]["level"] != "WARN" || units[0]["operator_actionable"] != true ||
		field(t, units[0], "external_outcome_unconfirmed") != true || units[0]["effect_state"] != "committed" {
		t.Fatalf("recovery settlement: %v", units)
	}
}

// A call cancelled while it waits for the job's mutation admission attempted
// no terminal write: cancelled with no effect, which follows the floor.
func TestCancelBeforeAdmissionRecordsNoEffect(t *testing.T) {
	s, logs, target := terminalRig(t, slog.LevelInfo, false)
	held, err := s.beginMutation(context.Background(), target.JobID)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Settle(ctx, target, terminalOwner, failedSettlement()); !errors.Is(err, context.Canceled) {
		t.Fatalf("settle while admission held: %v", err)
	}
	held()
	if _, err := s.ResolveLegacyResources(ctx, seam.JobResolveResourcesCommand{JobTarget: target}, terminalOwner, seam.HostProcessObservation{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("resolve on a cancelled context: %v", err)
	}
	_, units := logs.records(t)
	if len(units) != 2 {
		t.Fatalf("want two unit events, got %v", units)
	}
	for _, ev := range units {
		if ev["outcome"] != "cancelled" || ev["effect_state"] != "none" || ev["level"] != "INFO" || ev["operator_actionable"] == true {
			t.Fatalf("cancelled before admission: %v", ev)
		}
	}
	got, err := s.Get(context.Background(), target)
	if err != nil || got.State != seam.JobRunning {
		t.Fatalf("job changed by a cancelled call: %v %v", got.State, err)
	}
}

// Once the terminal write was attempted the effect stays unknown, and a store
// write failure stays failed: neither is folded into the no-effect case.
func TestAttemptedWriteEndsStayDistinct(t *testing.T) {
	cases := []struct {
		name         string
		err          error
		wrote        bool
		outcome, eff string
		level        string
		causeType    string
	}{
		{"cancelled before write", context.Canceled, false, "cancelled", "none", "INFO", ""},
		{"cancelled during write", fmt.Errorf("write: %w", context.Canceled), true, "cancelled", "unknown", "WARN", ""},
		{"store write failed", &Error{Code: seam.CodeJobInvalid, Message: "job file write failed", cause: errors.New("disk full")}, true, "failed", "unknown", "ERROR", "job_file_write"},
		{"store read failed", &Error{Code: seam.CodeJobInvalid, Message: "job file read failed", cause: errors.New("bad json")}, false, "failed", "none", "ERROR", "job_file_read"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			logs := &eventLog{}
			log := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
			func() {
				err := tc.err
				_, unit := diag.StartUnit(context.Background(), log, diag.UnitSpec{Kind: unitJobSettle})
				defer unit.End(&err)
				endTerminalFailure(unit, err, tc.wrote)
			}()
			_, units := logs.records(t)
			if len(units) != 1 {
				t.Fatalf("want one unit event, got %v", units)
			}
			ev := units[0]
			cause, _ := ev["cause"].(map[string]any)
			if ev["outcome"] != tc.outcome || ev["effect_state"] != tc.eff || ev["level"] != tc.level ||
				(tc.causeType != "" && cause["type"] != tc.causeType) {
				t.Fatalf("%s: %v", tc.name, ev)
			}
		})
	}
}
