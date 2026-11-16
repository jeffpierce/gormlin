package workexecution

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A start over a profile whose Jobs run finished settles the run's workers
// from their own job files: one start-up line says so, no worker is
// classified or delivered, and only the worker still running at the stop is
// attempted.
func TestRestartPassSettlesFinishedWorkersFromTheirRecords(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	parent := seam.ConversationCoordinate{ConversationID: "run-owner", StandingAgentID: "owner-agent", HeadID: "head", Generation: 1}
	run := seam.WorkProducerIdentity{Kind: seam.DAGRunWorkProducerKind, ResourceID: "run-1", PrincipalID: "principal", StandingAgentID: parent.StandingAgentID, ConversationID: parent.ConversationID}
	finished := []seam.OpaqueID{"worker-1", "worker-2"}
	for _, origin := range finished {
		writeChildJob(t, h, run, parent, origin, jobfiles.StateDone, true)
	}
	writeChildJob(t, h, run, parent, "worker-3", jobfiles.StateInterrupted, false)
	before := map[seam.OpaqueID][]byte{}
	for _, origin := range finished {
		before[origin] = readJob(t, root, origin)
	}

	out := &lockedBuffer{}
	s := conversation.NewStore(h, slog.New(slog.NewTextHandler(out, nil)))
	if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	if err = s.LoadChildOrigins(); err != nil {
		t.Fatal(err)
	}
	e := &Executor{store: s, log: slog.New(slog.NewTextHandler(out, nil)), interval: time.Millisecond, ctx: ctx,
		readConfig: func(context.Context) (config.Snapshot, error) { return config.Snapshot{Revision: 1}, nil }}
	e.restartPass(ctx)

	var captured string
	for _, line := range out.lines() {
		if strings.Contains(line, "restart result backlog captured") {
			captured = line
		}
		for _, origin := range finished {
			if strings.Contains(line, string(origin)) && (strings.Contains(line, "restart result reconciled") || strings.Contains(line, "restarted child")) {
				t.Fatalf("a finished worker was read again at start: %s", line)
			}
		}
	}
	t.Log(captured)
	for _, field := range []string{"examined=3", "settled=2", `settled_by="publication_settled=2"`, "leftover=1", `leftover_by="unfinished=1"`, "candidates=1"} {
		if !strings.Contains(captured, field) {
			t.Fatalf("start-up line lacks %s: %q", field, captured)
		}
	}
	if len(e.restart.entries) > 1 || (len(e.restart.entries) == 1 && e.restart.entries[0].candidate.Origin != "worker-3") {
		t.Fatalf("backlog holds more than the worker running at the stop: %+v", e.restart.entries)
	}
	for _, origin := range finished {
		if !bytes.Equal(readJob(t, root, origin), before[origin]) {
			t.Fatalf("the start rewrote finished worker %s", origin)
		}
	}
}

// writeChildJob writes a worker assignment the way an earlier process left
// it; with a result, the result was captured and its parent wake settled.
func writeChildJob(t *testing.T, h *homes.Homes, run seam.WorkProducerIdentity, parent seam.ConversationCoordinate, origin seam.OpaqueID, state string, withResult bool) {
	t.Helper()
	child := seam.ConversationCoordinate{ConversationID: origin + "-conversation", StandingAgentID: "worker-agent", HeadID: "head", Generation: 1}
	admission := seam.ChildAdmission{SchemaVersion: seam.ChildAdmissionSchema, WorkOriginID: origin, CommandID: origin + "-command", OperationID: origin + "-operation",
		ReceiptID: origin + "-receipt", Producer: run, ProducerRevision: 1, Source: parent, Destination: parent, Child: child, CreatedAt: time.Now().UTC()}
	binding := seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "route-type", VendorModelID: "model"}
	body := map[string]any{"admission": admission,
		"command":  seam.ChildCreateCommand{CommandID: admission.CommandID, ProducerRevision: 1, Source: parent, Destination: parent, ChildStandingAgentID: child.StandingAgentID, Title: string(origin)},
		"delivery": seam.WorkExecutionEnroll{WorkOriginID: origin, ProducerRevision: 1, ExpectedConfigRevision: 1, ParentBinding: &binding}}
	if withResult {
		obs := seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: origin + "-result", ReceiptID: origin + "-result-receipt", ResultSequence: 1,
			ChildWorkOriginID: origin, Producer: run, Parent: parent, Child: child, Outcome: seam.OutcomeCompleted,
			Source: seam.ChildResultSource{Kind: "provider_result", OperationID: origin + "-invocation", ReceiptID: origin + "-invocation-receipt"}}
		wakeCommand := seam.WakeCreateCommand{CommandID: origin + "-wake-command", ProducerRevision: 1, ParentWorkOriginID: &origin, Source: parent, Destination: parent,
			InboxOrigin: "agent", InboxSourceRef: "child result " + string(obs.ResultID), InboxChildResult: &seam.InboxChildResult{Kind: seam.InboxChildResultV1, ResultID: obs.ResultID}}
		pub := seam.ChildResultPublication{SchemaVersion: seam.ChildResultPublicationSchema, CommandID: origin + "-publication", ReceiptID: origin + "-publication-receipt",
			ResultID: obs.ResultID, ResultReceiptID: obs.ReceiptID, Wake: seam.WakeAdmission{WorkOriginID: origin + "-wake", CommandID: wakeCommand.CommandID,
				OperationID: origin + "-wake-operation", Producer: run, ParentWorkOriginID: &origin, Source: parent, Destination: parent}}
		body["results"] = []seam.ChildResultObservation{obs}
		body["publications"] = []seam.ChildResultPublication{pub}
		body["publication_progress"] = []map[string]any{{"publication": pub, "command": wakeCommand, "phase": "settled", "decision": map[string]any{"Wake": true, "Reason": "producer_outside_rule"}}}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Write(jobfiles.Job{ID: string(origin), Kind: "child", Title: string(origin), State: state, CreatedAt: admission.CreatedAt, Body: raw}); err != nil {
		t.Fatal(err)
	}
}

func readJob(t *testing.T, root string, origin seam.OpaqueID) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, "jobs", string(origin)+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
