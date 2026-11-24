package bridge

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func startupReviewPools(t *testing.T, h *homes.Homes) (*routing.Store, string) {
	t.Helper()
	store := routing.NewStore(h.Settings, slog.Default())
	pool, err := store.Save(context.Background(), routing.Pool{Name: "saved review pool", Members: []routing.Member{{
		Level: routing.LevelPtr(2), Route: seam.RouteModelIntent{AccountID: "account", RouteInstanceID: "route",
			RouteTypeID: "type", VendorModelID: "model", CredentialReference: "credential", BillingLaneID: "lane",
			ExecutionMode: seam.ExecutionModeOrdinary},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	return store, pool.ID
}

func checkStartupReviewRulings(t *testing.T, jobs *jobfiles.Store, endpoint seam.SurfaceEndpoint, parent seam.ConversationCoordinate, desktop, lan *startupPage, poolID string) {
	t.Helper()
	for _, item := range []struct {
		page                               *startupPage
		action, disposition, state, choice string
	}{
		{desktop, "accept_anyway", "review_accepted", "completed", ""},
		{lan, "cancel_task", "review_cancelled", "cancelled", ""},
		{lan, "retry_at", "review_retried", "pending", "pinned"},
		{lan, "retry_at", "review_retried", "pending", "member:0"},
		{lan, "retry_at", "retry_queued", "held", "rerun"},
	} {
		id := "cold-review-" + item.action
		if item.choice == "member:0" {
			id += "-member"
		}
		if item.choice == "rerun" {
			id += "-rerun"
		}
		at := time.Now().UTC()
		tasks := []any{map[string]any{"id": "task", "key": "review", "spec": map[string]string{"key": "review", "reviews": "work"},
			"state": "held", "reason": "review_no_verdict", "current_attempt": "attempt",
			"attempts": []any{map[string]any{"id": "attempt", "state": "completed", "created_at": at}}}}
		payload := map[string]string{"run_id": id, "task_id": "task", "command_id": id, "action": item.action}
		if item.action == "retry_at" {
			payload["retry_choice"] = item.choice
		}
		if item.choice == "pinned" || item.choice == "member:0" {
			tasks = []any{
				map[string]any{"id": "task", "key": "work", "state": "held", "reason": "review_rejected", "current_attempt": "attempt",
					"attempts": []any{map[string]any{"id": "attempt", "state": "completed", "created_at": at}}},
				map[string]any{"id": "reviewer", "key": "reviewer", "spec": map[string]string{"key": "reviewer", "reviews": "work"},
					"state": "held", "current_attempt": "review-attempt",
					"attempts": []any{map[string]any{"id": "review-attempt", "state": "completed",
						"review_verdict": map[string]string{"outcome": "rejected", "reasons": "review fixture"}}}},
			}
		}
		if item.choice == "member:0" {
			tasks[0].(map[string]any)["binding"] = map[string]any{"route_model": map[string]string{"pool_id": poolID}}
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
			(item.choice != "rerun" && reply.Payload["attempt_id"] != "attempt") || reply.Payload["receipt_id"] == nil {
			t.Fatalf("review ruling receipt: %#v", reply)
		}
		job, err := jobs.ReadActiveExact(id)
		var retained struct {
			Tasks []struct {
				State  string `json:"state"`
				Queued *struct {
					AttemptID     string `json:"attempt_id"`
					ReviewerRerun bool   `json:"reviewer_rerun"`
				} `json:"queued_retry"`
				Pending *struct {
					MemberIndex *int `json:"member_index"`
					MinLevel    int  `json:"min_level"`
				} `json:"pending_escalation"`
			} `json:"tasks"`
		}
		if err != nil || json.Unmarshal(job.Body, &retained) != nil || len(retained.Tasks) != len(tasks) || retained.Tasks[0].State != item.state {
			t.Fatalf("saved review ruling: %s (%v)", job.Body, err)
		}
		if item.choice == "member:0" {
			pending := retained.Tasks[0].Pending
			if pending == nil || pending.MemberIndex == nil || *pending.MemberIndex != 0 || pending.MinLevel != 2 {
				t.Fatalf("saved pool member retry: %s", job.Body)
			}
		}
		if item.choice == "rerun" {
			queued := retained.Tasks[0].Queued
			if queued == nil || !queued.ReviewerRerun || queued.AttemptID != reply.Payload["attempt_id"] {
				t.Fatalf("saved reviewer rerun: %s", job.Body)
			}
			item.page.invoke("command", rawEnvelope(t, seam.DAGControlSchema, id+"-replay", payload))
			replay := waitReply(t, item.page, id+"-replay")
			if replay.Payload["receipt_id"] != reply.Payload["receipt_id"] || replay.Payload["attempt_id"] != reply.Payload["attempt_id"] {
				t.Fatalf("reviewer rerun did not replay its exact receipt: %#v", replay)
			}
		}
		t.Logf("before full publication: %s %s saved as %s", item.action, item.choice, item.state)
	}
}
