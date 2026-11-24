package bridge

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func checkStartupReviewRulings(t *testing.T, jobs *jobfiles.Store, endpoint seam.SurfaceEndpoint, parent seam.ConversationCoordinate, desktop, lan *startupPage) {
	t.Helper()
	for _, item := range []struct {
		page                       *startupPage
		action, disposition, state string
	}{
		{desktop, "accept_anyway", "review_accepted", "completed"},
		{lan, "cancel_task", "review_cancelled", "cancelled"},
		{lan, "retry_at", "review_retried", "pending"},
	} {
		id := "cold-review-" + item.action
		at := time.Now().UTC()
		tasks := []any{map[string]any{"id": "task", "key": "review", "spec": map[string]string{"key": "review", "reviews": "work"},
			"state": "held", "reason": "review_no_verdict", "current_attempt": "attempt",
			"attempts": []any{map[string]any{"id": "attempt", "state": "completed", "created_at": at}}}}
		payload := map[string]string{"run_id": id, "task_id": "task", "command_id": id, "action": item.action}
		if item.action == "retry_at" {
			payload["retry_choice"] = "pinned"
			tasks = []any{
				map[string]any{"id": "task", "key": "work", "state": "held", "reason": "review_rejected", "current_attempt": "attempt",
					"attempts": []any{map[string]any{"id": "attempt", "state": "completed", "created_at": at}}},
				map[string]any{"id": "reviewer", "key": "reviewer", "spec": map[string]string{"key": "reviewer", "reviews": "work"},
					"state": "held", "current_attempt": "review-attempt",
					"attempts": []any{map[string]any{"id": "review-attempt", "state": "completed",
						"review_verdict": map[string]string{"outcome": "rejected", "reasons": "review fixture"}}}},
			}
		}
		body, err := json.Marshal(map[string]any{
			"run_id": id, "title": id, "state": "running", "revision": 1, "created_at": at,
			"principal": endpoint.PrincipalID, "endpoint": endpoint, "parent": parent, "sequence": at.UnixNano(),
			"tasks": tasks,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := jobs.Write(jobfiles.Job{ID: id, Kind: dag.KindDAG, Title: id, State: jobfiles.StateRunning, CreatedAt: at,
			Owner: jobfiles.Owner{ConversationID: string(parent.ConversationID), StandingAgentID: string(parent.StandingAgentID)}, Body: body}); err != nil {
			t.Fatal(err)
		}
		item.page.invoke("command", rawEnvelope(t, seam.DAGControlSchema, id, payload))
		reply := waitReply(t, item.page, id)
		if reply.Schema != seam.DAGMutationSchema || reply.Payload["disposition"] != item.disposition ||
			reply.Payload["attempt_id"] != "attempt" || reply.Payload["receipt_id"] == nil {
			t.Fatalf("review ruling receipt: %#v", reply)
		}
		job, err := jobs.ReadActiveExact(id)
		var retained struct {
			Tasks []struct {
				State string `json:"state"`
			} `json:"tasks"`
		}
		if err != nil || json.Unmarshal(job.Body, &retained) != nil || len(retained.Tasks) != len(tasks) || retained.Tasks[0].State != item.state {
			t.Fatalf("saved review ruling: %s (%v)", job.Body, err)
		}
		t.Logf("before full publication: %s saved as %s", item.action, item.state)
	}
}
