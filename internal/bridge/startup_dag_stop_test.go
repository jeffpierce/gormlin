package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/dagcontrol"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/hostwire"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestStartupDAGControlsReachRetainedOwner(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	conversations := conversation.NewStore(h, nil)
	if err := conversations.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	open := func() seam.SurfaceEndpoint {
		t.Helper()
		e, err := conversations.OpenEndpoint(ctx, "startup-dag-host")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conversations.CloseEndpoint(ctx, e) })
		return e
	}
	native, lan := open(), open()
	parent, err := conversations.EnsureStandingMain(ctx)
	if err != nil {
		t.Fatal(err)
	}
	coordinate := seam.ConversationCoordinate{ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID, HeadID: parent.HeadID, Generation: parent.Generation}
	for _, id := range []string{"stop-run", "cancel-run", "sibling-run"} {
		seedStartupDAGRun(t, h.Jobs, native, coordinate, id)
	}
	seedStartupDAGRetry(t, h.Jobs, native, coordinate)
	seedStartupDAGRun(t, h.Jobs, native, coordinate, "hold-run")
	log := slog.New(slog.NewTextHandler(startupDAGTestLog{t}, nil))
	lanes := NewLanes(log)
	defer lanes.Close(ctx)
	reviewPools, poolID := startupReviewPools(t, h)
	store, err := dag.NewStore(dag.StoreConfig{Homes: h, Conversations: conversations,
		Configuration: config.NewAuthority(config.Config{}, nil), Logger: log, ReviewPools: reviewPools})
	if err != nil {
		t.Fatal(err)
	}
	published := make(chan struct{})
	service, err := dagcontrol.New(ctx, dagcontrol.Config{Store: store, Conversations: conversations, Messages: noStartupDAGMessages{}, MessageRegistryReady: func() bool { return false }, Ready: published, Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	resolve := func() seam.DAGControl { return service }
	desktopPage, lanPage := &startupPage{}, &viewerPromotionPage{}
	gate := AttachStartup(desktopPage, StartupDeps{StartupDAG: resolve, Endpoint: &native, Lanes: lanes, Log: log})
	defer gate.Close()
	early := Deps{StartupDAG: resolve, Endpoint: &lan, Lanes: lanes, Conversations: conversations, Journal: &startupJournalStub{}, Log: log}
	ready := hostwire.HostReady{Schema: hostwire.SchemaHostReady, HostIncarnation: "startup-dag", ChatOnly: true, Endpoint: &lan}
	viewer, err := NewStartupViewerSession(lanPage, early, ready)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Retire(ctx)
	nativeReady := ready
	nativeReady.Endpoint = &native
	if err := gate.PostReady(nativeReady); err != nil {
		t.Fatal(err)
	}
	if err := viewer.Start(); err != nil {
		t.Fatal(err)
	}
	send := func(page *startupPage, command, action, run string) replyView {
		t.Helper()
		payload := map[string]any{"command_id": command, "action": action, "run_id": run}
		if action == "cancel" || action == "retry" {
			payload["task_id"] = "task"
		}
		started := time.Now()
		page.invoke("command", rawEnvelope(t, seam.DAGControlSchema, command, payload))
		reply := waitReply(t, page, command)
		t.Logf("%s round trip %s: %v", command, time.Since(started), reply.Payload)
		return reply
	}
	for _, page := range []*startupPage{desktopPage, &lanPage.startupPage} {
		assertStartupDAGRow(t, page, "stop-run")
	}
	for _, request := range []struct {
		page                              *startupPage
		command, action, run, disposition string
	}{
		{desktopPage, "native-stop", "stop_run", "stop-run", "stop_requested"},
		{&lanPage.startupPage, "lan-cancel", "cancel", "cancel-run", "cancel_requested"},
	} {
		reply := send(request.page, request.command, request.action, request.run)
		if reply.Schema != seam.DAGMutationSchema || reply.Payload["run_id"] != request.run ||
			reply.Payload["command_id"] != request.command || reply.Payload["disposition"] != request.disposition ||
			reply.Payload["receipt_id"] == "" || reply.Payload["receipt_id"] == nil {
			t.Fatalf("DAG receipt: %#v", reply)
		}
		if request.action == "cancel" && (reply.Payload["task_id"] != "task" || reply.Payload["attempt_id"] != "attempt") {
			t.Fatalf("unqualified Cancel: %#v", reply)
		}
	}
	if reply := send(&lanPage.startupPage, "missing-run", "stop_run", "no-such-run"); reply.Schema != SchemaBridgeError || reply.Payload["code"] != string(seam.CodeDAGInvalid) {
		t.Fatalf("missing target: %#v", reply)
	}
	for _, id := range []string{"stop-run", "cancel-run", "sibling-run"} {
		job, err := h.Jobs.ReadActiveExact(id)
		if err != nil {
			t.Fatal(err)
		}
		var saved struct {
			StopRequested bool `json:"stop_requested"`
			Tasks         []struct {
				Current  string `json:"current_attempt"`
				Attempts []struct {
					ID              string `json:"id"`
					CancelRequested bool   `json:"cancel_requested"`
					Origin          string `json:"work_origin_id"`
				} `json:"attempts"`
			} `json:"tasks"`
		}
		if err := json.Unmarshal(job.Body, &saved); err != nil {
			t.Fatal(err)
		}
		if len(saved.Tasks) != 1 || len(saved.Tasks[0].Attempts) != 1 {
			t.Fatalf("unexpected enrollment: %s", job.Body)
		}
		attempt := saved.Tasks[0].Attempts[0]
		if saved.StopRequested != (id == "stop-run") || attempt.CancelRequested != (id != "sibling-run") ||
			saved.Tasks[0].Current != "attempt" || attempt.ID != "attempt" || attempt.Origin != "" {
			t.Fatalf("retained state for %s: %+v", id, saved)
		}
		t.Logf("independent read %s: envelope=%s stop=%t attempt=%s cancel=%t", id, job.State, saved.StopRequested, attempt.ID, attempt.CancelRequested)
	}
	retry := send(&lanPage.startupPage, "lan-retry", "retry", "retry-run")
	if retry.Schema != seam.DAGMutationSchema || retry.Payload["disposition"] != "retry_queued" ||
		retry.Payload["receipt_id"] == nil || retry.Payload["attempt_id"] == nil {
		t.Fatalf("Retry was not accepted before publication: %#v", retry)
	}
	saved, err := h.Jobs.ReadActiveExact("retry-run")
	if err != nil {
		t.Fatal(err)
	}
	var retained struct {
		Tasks []struct {
			Current string `json:"current_attempt"`
			Queued  *struct {
				CommandID string `json:"command_id"`
				AttemptID string `json:"attempt_id"`
			} `json:"queued_retry"`
		} `json:"tasks"`
	}
	if json.Unmarshal(saved.Body, &retained) != nil || len(retained.Tasks) != 1 ||
		retained.Tasks[0].Current != "attempt" || retained.Tasks[0].Queued == nil ||
		retained.Tasks[0].Queued.CommandID != "lan-retry" || retained.Tasks[0].Queued.AttemptID != retry.Payload["attempt_id"] {
		t.Fatalf("Retry was not retained behind the execution owner: %s", saved.Body)
	}
	lanPage.startupPage.invoke("command", rawEnvelope(t, seam.DAGHoldRulingSchema, "lan-ruling", map[string]any{
		"command_id": "lan-ruling", "trace_id": "lan-ruling", "run_id": "hold-run", "task_id": "task",
		"action": "reply", "reply": "Continue with the saved assignment.",
	}))
	ruling := waitReply(t, &lanPage.startupPage, "lan-ruling")
	if ruling.Schema != seam.DAGHoldMutationSchema || ruling.Payload["disposition"] != "ruling_recorded" ||
		ruling.Payload["receipt_id"] == nil || ruling.Payload["ruling_id"] == nil {
		t.Fatalf("hold ruling was not accepted before publication: %#v", ruling)
	}
	job, err := h.Jobs.ReadActiveExact("hold-run")
	if err != nil {
		t.Fatal(err)
	}
	var ruled struct {
		Holds []struct {
			State  string `json:"state"`
			Ruling struct {
				ReceiptID string `json:"receipt_id"`
			} `json:"ruling"`
		} `json:"holds"`
	}
	if json.Unmarshal(job.Body, &ruled) != nil || len(ruled.Holds) != 1 ||
		ruled.Holds[0].State != "ruled" || ruled.Holds[0].Ruling.ReceiptID != ruling.Payload["receipt_id"] {
		t.Fatalf("hold ruling did not reach the saved run: %s", job.Body)
	}
	checkStartupReviewRulings(t, h.Jobs, native, coordinate, desktopPage, &lanPage.startupPage, poolID)
	if gate.Depth() != 0 || viewer.ingress.Load().phase != viewerEarly {
		t.Fatal("controls depended on full publication")
	}
}

func seedStartupDAGRetry(t *testing.T, jobs *jobfiles.Store, endpoint seam.SurfaceEndpoint, parent seam.ConversationCoordinate) {
	t.Helper()
	at := time.Now().UTC()
	body, err := json.Marshal(map[string]any{
		"run_id": "retry-run", "title": "retry-run", "state": "failed", "revision": 1, "created_at": at,
		"principal": endpoint.PrincipalID, "endpoint": endpoint, "sequence": at.UnixNano(), "parent": parent,
		"tasks": []any{map[string]any{"id": "task", "key": "task", "state": "failed", "current_attempt": "attempt",
			"attempts": []any{map[string]any{"id": "attempt", "state": "failed", "created_at": at, "config_revision": 1}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := jobs.Write(jobfiles.Job{ID: "retry-run", Kind: dag.KindDAG, Title: "retry-run", State: jobfiles.StateFailed, CreatedAt: at,
		Owner: jobfiles.Owner{ConversationID: string(parent.ConversationID), StandingAgentID: string(parent.StandingAgentID)}, Body: body}); err != nil {
		t.Fatal(err)
	}
}

type noStartupDAGMessages struct{}

func (noStartupDAGMessages) Cancel(context.Context, seam.OpaqueID) (seam.CancelOutcome, error) {
	panic("a reservation with no child must never signal a message operation")
}

func assertStartupDAGRow(t *testing.T, page *startupPage, run string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for i := 0; ; i++ {
		corr := fmt.Sprintf("run-list-%d", i)
		page.invoke("query", rawEnvelope(t, seam.DAGRunSummariesQuerySchema, corr, map[string]any{}))
		reply := waitReply(t, page, corr)
		if reply.Schema != seam.DAGRunSummariesPageSchema {
			t.Fatalf("run list before full readiness: %#v", reply)
		}
		if reply.Payload["state"] == "ready" {
			rows, _ := reply.Payload["runs"].([]any)
			found := false
			for _, row := range rows {
				if row.(map[string]any)["run_id"] == run {
					found = true
				}
			}
			if !found {
				t.Fatalf("saved run missing from list: %#v", reply)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("saved run list did not become ready: %#v", reply)
		}
		time.Sleep(10 * time.Millisecond)
	}
	page.invoke("query", rawEnvelope(t, seam.DAGQuerySchema, "run-detail", map[string]any{"run_id": run, "limit": 1}))
	reply := waitReply(t, page, "run-detail")
	detail, _ := reply.Payload["run"].(map[string]any)
	if reply.Schema != seam.DAGSnapshotSchema || detail["run_id"] != run {
		t.Fatalf("run detail before full readiness: %#v", reply)
	}
	t.Logf("Jobs list and detail returned %s before full readiness", run)
}

type startupDAGTestLog struct{ t *testing.T }

func (w startupDAGTestLog) Write(p []byte) (int, error) {
	w.t.Logf("%s", p)
	return len(p), nil
}

// A reservation retained by a previous host before it attached a child.
func seedStartupDAGRun(t *testing.T, jobs *jobfiles.Store, e seam.SurfaceEndpoint, parent seam.ConversationCoordinate, id string) {
	t.Helper()
	at := time.Now().UTC()
	fields := map[string]any{
		"run_id": id, "title": id, "state": "running", "revision": 1, "created_at": at,
		"principal": e.PrincipalID, "endpoint": e, "sequence": at.UnixNano(),
		"parent": parent,
		"tasks": []any{map[string]any{"id": "task", "key": "task", "state": "pending", "current_attempt": "attempt",
			"attempts": []any{map[string]any{"id": "attempt", "state": "pending", "created_at": at, "config_revision": 1,
				"admission_pending": seam.ChildCreateCommand{CommandID: seam.OpaqueID(id + "-reserve")}}}}},
	}
	if id == "hold-run" {
		fields["holds"] = []any{map[string]any{"id": "worker-hold", "sequence": 1, "task_id": "task", "attempt_id": "attempt",
			"operation_id": "previous-operation", "tool_call_id": "hold-tool", "state": "open", "generation": 1,
			"question": "May I continue?", "created_at": at, "updated_at": at}}
	}
	body, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if err := jobs.Write(jobfiles.Job{ID: id, Kind: dag.KindDAG, Title: id, State: jobfiles.StateRunning, CreatedAt: at,
		Owner: jobfiles.Owner{ConversationID: string(parent.ConversationID), StandingAgentID: string(parent.StandingAgentID)}, Body: body}); err != nil {
		t.Fatal(err)
	}
}
