package jobs

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestDetachedResultRevalidatesExitEvidenceAfterPersistence(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		seen, killed, survived []string
	}{
		{name: "empty lists are omitted on disk", seen: []string{}, killed: []string{}, survived: []string{}},
		{name: "named descendants stay exact", seen: []string{"2:example", "3:example"}, killed: []string{"2:example"}, survived: []string{"3:example"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			s, h := observerFixture(t)
			defer h.Close()
			target := seam.JobTarget{JobID: "exit-evidence", JobAttemptID: "attempt"}
			owner := seam.HostProcessIdentity{MachineID: "machine", PID: 1, CreationToken: "created"}
			at := time.Now().UTC()
			seed := body{Record: seam.JobRecord{JobTarget: target, JobStartIntent: seam.JobStartIntent{Owner: owner},
				ReceiptID: "receipt", State: seam.JobRunning, CreatedAt: at, UpdatedAt: at},
				Waiter: &seam.JobWaiter{JobWaiterTarget: seam.JobWaiterTarget{JobWaiterIdentity: seam.JobWaiterIdentity{JobTarget: target, WaiterID: "waiter"}},
					State: seam.JobWaiterTransferred, TransferCommandID: "transfer"}}
			if err := s.save(seed); err != nil {
				t.Fatal(err)
			}
			exit := &seam.JobProcessExit{RootExited: true, ObservedAt: at, EscapedSeen: tc.seen, EscapedKilled: tc.killed, EscapedSurvived: tc.survived}
			if _, err := s.Settle(ctx, target, owner, seam.JobSettlement{Outcome: seam.JobInterrupted, ReasonCode: "synthetic_observation", Exit: exit}); err != nil {
				t.Fatal(err)
			}
			rows, err := s.PendingJobResults(ctx, 10)
			if err != nil || len(rows) != 1 || rows[0].Result.Source != target {
				t.Fatalf("terminal result must remain publishable after the JSON round trip: rows=%+v err=%v", rows, err)
			}
			got := rows[0].Result.Exit
			if !reflect.DeepEqual(got.EscapedSeen, append([]string(nil), tc.seen...)) ||
				!reflect.DeepEqual(got.EscapedKilled, append([]string(nil), tc.killed...)) ||
				!reflect.DeepEqual(got.EscapedSurvived, append([]string(nil), tc.survived...)) {
				t.Fatalf("escape evidence changed: %+v", got)
			}
			for _, change := range []func(*seam.JobTerminalResult){
				func(r *seam.JobTerminalResult) { r.SourceReceiptID = "different-receipt" },
				func(r *seam.JobTerminalResult) { r.Exit.EscapedSeen = []string{"4:different"} },
			} {
				stale := rows[0]
				copyOfExit := *stale.Result.Exit
				stale.Result.Exit = &copyOfExit
				change(&stale.Result)
				s.mu.Lock()
				_, _, err := s.retainedOutboxRow(stale)
				s.mu.Unlock()
				var typed *Error
				if !errors.As(err, &typed) || typed.Code != seam.CodeJobConflict {
					t.Fatalf("different immutable result must still be refused: %v", err)
				}
			}
		})
	}
}
