package dag

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestReviewRetryRechecksHoldAfterConflictingWrite(t *testing.T) {
	for _, change := range []string{"unrelated", "new verdict", "closed"} {
		t.Run(change, func(t *testing.T) {
			s, run, endpoint, _ := heldReviewRun(t)
			cmd := agentRuling(run, endpoint, "op-parent", "Try again.")
			cmd.Action, cmd.RetryChoice = seam.DAGActionRetryAt, "pinned"
			ctx := context.WithValue(context.Background(), retainedReviewRulingKey{}, run.RunID)
			if err := s.admissionMutate(ctx, run.RunID, func(r *runDoc) error { r.task(cmd.TaskID).Binding.RouteModel = nil; return nil }); err != nil {
				t.Fatal(err)
			}
			real := pinnedRunWrite
			t.Cleanup(func() { pinnedRunWrite = real })
			// Let another update win the first comparison, under the same file pin.
			pinnedRunWrite = func(ctx context.Context, a *runWriteAttempt) (bool, bool, error) {
				pinnedRunWrite = real
				other, err := decodeRun(a.expected)
				if err != nil {
					t.Fatal(err)
				}
				other.Title = "concurrent update"
				switch change {
				case "new verdict":
					other.task("reviewer").Attempts[0].Verdict.Reasons = "different findings"
				case "closed":
					other.task(cmd.TaskID).State = "completed"
				}
				next := a.expected
				next.Body, err = json.Marshal(other)
				if err != nil {
					t.Fatal(err)
				}
				a.prepared = jobfiles.PrepareActiveReplacement(next)
				if ok, _, err := real(ctx, a); !ok || err != nil {
					t.Fatalf("competing write: %t %v", ok, err)
				}
				return false, false, jobfiles.ErrFinalizationChanged
			}
			_, err := s.reviewHoldControl(ctx, cmd)
			saved, _, readErr := s.exactRun(run.RunID)
			if readErr != nil || saved.Title != "concurrent update" {
				t.Fatalf("lost competing write: %v cmd: %v", readErr, err)
			}
			want := change == "unrelated"
			if (err == nil) != want || (saved.task(cmd.TaskID).Pending != nil) != want {
				t.Fatalf("retry wanted=%t err=%v pending=%+v", want, err, saved.task(cmd.TaskID).Pending)
			}
		})
	}
}
