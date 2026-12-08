package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/dagcontrol"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestDAGReadRetainsLargeRuns(t *testing.T) {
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
	endpoint, err := conversations.OpenEndpoint(ctx, "large-dag-host")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := conversations.CloseEndpoint(ctx, endpoint); err != nil {
			t.Error(err)
		}
	}()
	parent, err := conversations.EnsureStandingMain(ctx)
	if err != nil {
		t.Fatal(err)
	}
	coordinate := seam.ConversationCoordinate{ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID, HeadID: parent.HeadID, Generation: parent.Generation}
	cases := []struct {
		name              string
		tasks, wantAgents int
	}{
		{"repeated-agent", 150, 1},
		{"distinct-agents", 150, 151},
	}
	for _, tc := range cases {
		seedLargeDAGReadRun(t, h.Jobs, endpoint, coordinate, tc.name, tc.tasks, tc.wantAgents > 1)
	}

	log := slog.New(slog.NewTextHandler(startupDAGTestLog{t}, &slog.HandlerOptions{Level: slog.LevelDebug}))
	authority := config.NewAuthority(config.Config{}, log)
	definitions := &countedDAGReadAgents{}
	authority.SetStandingAgentEntries(definitions)
	store, err := dag.NewStore(dag.StoreConfig{Homes: h, Conversations: conversations, Configuration: authority, Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	// Leave the executor unpublished. These terminal records exercise only
	// the same read owner, route and reply codec that Jobs/Board use.
	service, err := dagcontrol.New(ctx, dagcontrol.Config{Store: store, Conversations: conversations,
		Messages: noStartupDAGMessages{}, Ready: make(chan struct{}), Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	lanes := NewLanes(log)
	defer lanes.Close(ctx)
	page := &startupPage{}
	Attach(page, Deps{DAG: service, Endpoint: &endpoint, Lanes: lanes, Log: log})

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := definitions.reads.Load()
			page.invoke("query", rawEnvelope(t, seam.DAGQuerySchema, tc.name, map[string]any{"run_id": tc.name}))
			reply := waitReply(t, page, tc.name)
			if reply.Schema != seam.DAGSnapshotSchema {
				t.Fatalf("run detail read refused: %v", reply.Payload)
			}
			run, _ := reply.Payload["run"].(map[string]any)
			tasks, _ := run["tasks"].([]any)
			agents, _ := reply.Payload["agents"].([]any)
			if run["run_id"] != tc.name || len(tasks) != tc.tasks || len(agents) != tc.wantAgents {
				t.Fatalf("received run=%v tasks=%d agents=%d, want %s/%d/%d", run["run_id"], len(tasks), len(agents), tc.name, tc.tasks, tc.wantAgents)
			}
			for i, row := range tasks {
				if row.(map[string]any)["task_id"] != fmt.Sprintf("task-%03d", i+1) {
					t.Fatalf("unexpected task at index %d: %v", i, row)
				}
			}
			if reads := definitions.reads.Load() - before; reads != int64(tc.wantAgents) {
				t.Fatalf("definition reads=%d, want %d", reads, tc.wantAgents)
			}
			t.Logf("%s returned %d persisted tasks and %d agent rows, one definition read per agent", reply.Schema, len(tasks), len(agents))
		})
	}
}

func seedLargeDAGReadRun(t *testing.T, jobs *jobfiles.Store, endpoint seam.SurfaceEndpoint, parent seam.ConversationCoordinate, id string, count int, distinct bool) {
	t.Helper()
	at := time.Now().UTC()
	tasks := make([]map[string]any, 0, count)
	for i := 1; i <= count; i++ {
		key := fmt.Sprintf("task-%03d", i)
		agent := parent.StandingAgentID
		if distinct {
			agent = seam.OpaqueID("agent:" + key + ":main")
		}
		tasks = append(tasks, map[string]any{"id": key, "key": key, "state": "cancelled",
			"spec": seam.DAGTaskSpec{Key: key, Title: key, StandingAgentID: agent, Instructions: "Synthetic task."}})
	}
	body, err := json.Marshal(map[string]any{
		"run_id": id, "title": id, "state": "cancelled", "revision": 1, "created_at": at, "ended_at": at,
		"principal": endpoint.PrincipalID, "endpoint": endpoint, "sequence": at.UnixNano(), "parent": parent, "tasks": tasks,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := jobs.Write(jobfiles.Job{ID: id, Kind: dag.KindDAG, Title: id, State: jobfiles.StateCancelled, CreatedAt: at,
		Owner: jobfiles.Owner{ConversationID: string(parent.ConversationID), StandingAgentID: string(parent.StandingAgentID)}, Body: body}); err != nil {
		t.Fatal(err)
	}
}

type countedDAGReadAgents struct{ reads atomic.Int64 }

func (a *countedDAGReadAgents) ReadStandingAgent(_ context.Context, id seam.OpaqueID) (*seam.StandingAgentDefinition, error) {
	a.reads.Add(1)
	return &seam.StandingAgentDefinition{DisplayName: string(id), Enabled: true}, nil
}

func (*countedDAGReadAgents) ListStandingAgents(context.Context) ([]seam.StandingAgentDefinition, []seam.StandingAgentRefusal, error) {
	return nil, nil, nil
}

func TestJobsReadLogsUnderlyingCause(t *testing.T) {
	cause := seam.TypedError{Code: seam.CodeAgentUnavailable, Message: "Agent unavailable.",
		UnderlyingCause: seam.UnderlyingCause{Source: "config", Type: "projection_authority_unavailable"}}
	for _, err := range []error{cause, fmt.Errorf("wrapped: %w", &cause)} {
		var output bytes.Buffer
		log := slog.New(slog.NewJSONHandler(&output, nil))
		now := time.Now()
		logJobsRead(log, Envelope{SchemaVersion: seam.DAGQuerySchema}, now, now, 0, 0, "read_failed", err)
		var entry map[string]any
		if err := json.Unmarshal(output.Bytes(), &entry); err != nil {
			t.Fatal(err)
		}
		if entry["msg"] != "jobs bridge read failed" || entry["code"] != string(cause.Code) ||
			entry["cause_source"] != cause.UnderlyingCause.Source || entry["cause_type"] != cause.UnderlyingCause.Type {
			t.Fatalf("Jobs read failure dropped its typed cause: %s", output.Bytes())
		}
		t.Logf("jobs bridge read failed code=%s cause_source=%s cause_type=%s", entry["code"], entry["cause_source"], entry["cause_type"])
	}
}
