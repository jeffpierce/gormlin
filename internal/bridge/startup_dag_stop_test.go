package bridge

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/dagcontrol"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/hostwire"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestStartupDAGStopAndCancelReachRetainedOwner(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	conversations := conversation.NewStore(h, nil)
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
	for _, id := range []string{"stop-run", "cancel-run", "sibling-run"} {
		seedStartupDAGRun(t, h.Jobs, native, id)
	}
	log := slog.New(slog.NewTextHandler(startupDAGTestLog{t}, nil))
	lanes := NewLanes(log)
	defer lanes.Close(ctx)
	var owner atomic.Pointer[dagcontrol.Service]
	resolve := func() seam.DAGControl {
		if service := owner.Load(); service != nil {
			return service
		}
		return nil
	}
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
	if err := viewer.Start(); err != nil {
		t.Fatal(err)
	}
	send := func(page *startupPage, command, action, run string) replyView {
		t.Helper()
		payload := map[string]any{"command_id": command, "action": action, "run_id": run}
		if action == "cancel" {
			payload["task_id"] = "task"
		}
		started := time.Now()
		page.invoke("command", rawEnvelope(t, seam.DAGControlSchema, command, payload))
		reply := waitReply(t, page, command)
		t.Logf("%s round trip %s: %v", command, time.Since(started), reply.Payload)
		return reply
	}
	if reply := send(desktopPage, "owner-absent", "stop_run", "stop-run"); reply.Schema != SchemaBridgeError || reply.Payload["code"] != string(seam.CodeRouteUnavailable) {
		t.Fatalf("missing owner: %#v", reply)
	}
	store, err := dag.NewStore(dag.StoreConfig{Homes: h, Conversations: conversations,
		Configuration: config.NewAuthority(config.Config{}, nil), Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	messages := message.New(message.Config{})
	defer messages.Close()
	published := make(chan struct{})
	service, err := dagcontrol.New(ctx, dagcontrol.Config{Store: store, Conversations: conversations, Messages: messages, Ready: published, Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	owner.Store(service)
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
	if gate.Depth() != 0 || viewer.ingress.Load().phase != viewerEarly {
		t.Fatal("controls depended on full publication")
	}
}

type startupDAGTestLog struct{ t *testing.T }

func (w startupDAGTestLog) Write(p []byte) (int, error) {
	w.t.Logf("%s", p)
	return len(p), nil
}

// A reservation retained by a previous host before it attached a child.
func seedStartupDAGRun(t *testing.T, jobs *jobfiles.Store, e seam.SurfaceEndpoint, id string) {
	t.Helper()
	at := time.Now().UTC()
	body, err := json.Marshal(map[string]any{
		"run_id": id, "title": id, "state": "running", "revision": 1, "created_at": at,
		"principal": e.PrincipalID, "endpoint": e,
		"parent": seam.ConversationCoordinate{ConversationID: "parent", StandingAgentID: "agent"},
		"tasks": []any{map[string]any{"id": "task", "key": "task", "state": "pending", "current_attempt": "attempt",
			"attempts": []any{map[string]any{"id": "attempt", "state": "pending", "created_at": at,
				"admission_pending": seam.ChildCreateCommand{CommandID: seam.OpaqueID(id + "-reserve")}}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := jobs.Write(jobfiles.Job{ID: id, Kind: dag.KindDAG, Title: id, State: jobfiles.StateRunning, CreatedAt: at,
		Owner: jobfiles.Owner{ConversationID: "parent", StandingAgentID: "agent"}, Body: body}); err != nil {
		t.Fatal(err)
	}
}
