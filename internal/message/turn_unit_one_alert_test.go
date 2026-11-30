package message

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A credential failure before dispatch pages once: the turn's own ERROR
// event carries its cause, and no separate WARN line repeats it.
func TestCredentialFailurePagesOnceAsTheTurn(t *testing.T) {
	cases := []struct {
		name      string
		resolvers func() map[seam.OpaqueID]seam.CredentialResolver
		causeType string
	}{
		{"resolve failed", func() map[seam.OpaqueID]seam.CredentialResolver {
			return map[seam.OpaqueID]seam.CredentialResolver{testBindingID: &fakeResolver{ref: "credref-turn-unit", failErr: errors.New("keychain locked")}}
		}, "resolve_failed"},
		{"no resolver", func() map[seam.OpaqueID]seam.CredentialResolver { return nil }, "resolver_not_registered"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := watchTurns(t)
			a, cmd := turnRig(t, w, completes)
			a.resolvers = tc.resolvers()
			if _, err := a.Send(context.Background(), cmd, &fakeSink{}); err != nil {
				t.Fatal(err)
			}
			ev := w.next(t)
			if ev.Level != slog.LevelError || ev.Cause.Type != tc.causeType || ev.Effect != seam.EffectNone ||
				field(ev, "decision_point").String() != "route_selection" {
				t.Fatalf("turn = %s %s effect %s cause %+v; want one ERROR turn with the credential cause", ev.Level, ev.Outcome, ev.Effect, ev.Cause)
			}
			alerts := w.alertsOnceTurnWritten(t)
			// The rig has no goal authority, so its own related-goal WARN (a
			// different cause) is expected; count only what this failure writes.
			turns := 0
			for _, msg := range alerts {
				switch {
				case msg == diag.UnitEventMessage:
					turns++
				case strings.Contains(msg, "credential"):
					t.Fatalf("the credential failure also wrote %q at WARN or above: %q", msg, alerts)
				}
			}
			if turns != 1 {
				t.Fatalf("records at WARN or above = %q; want the turn's %s once", alerts, diag.UnitEventMessage)
			}
		})
	}
}

// alertsOnceTurnWritten returns the WARN-or-above records once the turn's own
// record has reached the logger, which may lag its listener.
func (w *turnEvents) alertsOnceTurnWritten(t *testing.T) []string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		w.mu.Lock()
		alerts := append([]string(nil), w.alerts...)
		w.mu.Unlock()
		for _, msg := range alerts {
			if msg == diag.UnitEventMessage {
				return alerts
			}
		}
		if time.Now().After(deadline) {
			return alerts
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// send's cleanup keeps the committed effect of a same-command replay that
// saved a pending decision; a plain same-command replay still ends with none.
func TestSendCleanupKeepsAReplaysCommittedEffect(t *testing.T) {
	for _, saved := range []bool{true, false} {
		w := watchTurns(t)
		a, cmd := turnRig(t, w, completes)
		_, turn := a.startTurn(context.Background(), "op-replayed", cmd)
		existing := seam.Accepted{Envelope: seam.Envelope{OperationID: "op-replayed"}, State: seam.AcceptanceRejected}
		ctx, _ := seam.WithWorkDecisionSaves(diag.ContextWithUnit(context.Background(), turn))
		if saved {
			seam.NoteWorkDecisionSaved(ctx, seam.WorkAdmissionDecision{DecisionID: "decision-2", Observation: existing})
		}
		noteSendDecision(turn, existing, "same_command_replay")
		noteSavedPendingDecision(ctx, turn, existing)
		var err error
		settleUnqueuedTurn(turn, err) // what send's deferred cleanup runs
		causeFromReturnedError(turn, err)
		turn.End(&err)
		ev := w.next(t)
		want := seam.EffectNone
		if saved {
			want = seam.EffectCommitted
		}
		if ev.Effect != want || (saved && !strings.HasPrefix(field(ev, "decision").String(), "replay_saved")) {
			t.Fatalf("saved=%v: effect %s decision %q; want %s", saved, ev.Effect, field(ev, "decision"), want)
		}
		if _, held := turnEffects.Load(turn); held {
			t.Fatal("an ended turn is still in turnEffects")
		}
	}
}
