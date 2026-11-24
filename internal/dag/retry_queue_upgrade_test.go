package dag

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestQueuedRetryReplaysAnEarlierSynchronousResult(t *testing.T) {
	for _, final := range []bool{true, false} {
		name := "run marker only"
		if final {
			name = "finished command record"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			s, cmd := queuedRetryFixture(t)
			request, err := canonicalDAGControlRequest(cmd)
			if err != nil {
				t.Fatal(err)
			}
			req := jobfiles.DAGReplayRequest{
				PrincipalID: string(cmd.Endpoint.PrincipalID), CommandID: string(cmd.CommandID),
				Operation: string(cmd.Action), RunID: string(cmd.RunID), CanonicalRequest: request,
			}
			intent, err := s.findOrBeginReplay(ctx, req)
			if err != nil || !intent.Created {
				t.Fatalf("seed old retry: %+v, %v", intent, err)
			}
			// Old Retry receipts used the catalog revision, which is independent
			// of the revision of this run's exact body.
			old := seam.DAGMutation{
				SchemaVersion: seam.DAGMutationSchema, CommandID: cmd.CommandID,
				ReceiptID: "old-retry-receipt", RunID: cmd.RunID, TaskID: cmd.TaskID,
				AttemptID: "old-retry-attempt", Revision: 50, Disposition: "retried",
			}
			if final {
				s.finishReplay(ctx, intent.Job, replayMutationOutcome(&old))
			} else {
				err = s.mutateRun(cmd.RunID, true, func(run *runDoc) error {
					marker := &runControlReplayMarker{
						IntentJobID: intent.Job.ID, PrincipalID: cmd.Endpoint.PrincipalID,
						CommandID: cmd.CommandID, Request: request,
					}
					attachControlReplayMarker(context.WithValue(ctx, controlReplayKey{}, marker), run, old)
					run.touch()
					return nil
				}, nil)
				if err != nil {
					t.Fatal(err)
				}
			}
			got, err := s.QueuePlainRetry(ctx, cmd)
			if err != nil || got != old {
				t.Fatalf("Retry replay = %+v, %v; want %+v", got, err, old)
			}
			if keys, err := s.PendingRetryKeys(cmd.RunID); err != nil || len(keys) != 0 {
				t.Fatalf("legacy replay queued fresh work: %+v, %v", keys, err)
			}
		})
	}
}
