package workexecution

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) lines() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Split(strings.TrimSpace(b.buf.String()), "\n")
}

// An executor started over a profile whose Jobs run finished, but for one
// worker still running at the stop, settles that worker once on its start: one
// receipt with the counts and one line for that worker; the finished workers'
// job files are not rewritten; nothing is delivered to the run's parent; the
// worker's job carries its settlement and its interrupted outcome.
func TestExecutorStartSettlesEarlierWorkersOnce(t *testing.T) {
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
	log := slog.New(slog.NewTextHandler(out, nil))
	s := conversation.NewStore(h, log)
	if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	if err = s.LoadChildOrigins(); err != nil {
		t.Fatal(err)
	}
	authority := message.New(message.Config{Store: s, Journal: s})
	defer authority.Close()
	e, err := New(ctx, Config{Store: s, Messages: authority, Logger: log,
		ReadConfig: func(context.Context) (config.Snapshot, error) { return config.Snapshot{Revision: 1}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-e.restartDone:
	case <-time.After(30 * time.Second):
		t.Fatal("the start settlement did not end")
	}
	e.Close()

	var receipts, settled []string
	for _, line := range out.lines() {
		switch {
		case strings.Contains(line, "conversation.child.start_settlement"):
			receipts = append(receipts, line)
		case strings.Contains(line, "conversation.child.settled_at_start"):
			settled = append(settled, line)
		case strings.Contains(line, "level=WARN") || strings.Contains(line, "level=ERROR"):
			t.Errorf("the start logged a warning: %s", line)
		}
	}
	t.Log(receipts)
	if len(receipts) != 1 {
		t.Fatalf("want one start receipt, got %q", receipts)
	}
	for _, field := range []string{"examined=3", "settled_now=1", `settled_now_by="unfinished=1"`, "already_settled=2", `already_by="publication_settled=2"`, "interrupted_recorded=1"} {
		if !strings.Contains(receipts[0], field) {
			t.Fatalf("start receipt lacks %s: %q", field, receipts[0])
		}
	}
	if len(settled) != 1 || !strings.Contains(settled[0], "child_origin_id=worker-3") || !strings.Contains(settled[0], "cause=unfinished") {
		t.Fatalf("want one settlement line, for worker-3: %q", settled)
	}
	for _, origin := range finished {
		if !bytes.Equal(readJob(t, root, origin), before[origin]) {
			t.Fatalf("the start rewrote finished worker %s", origin)
		}
	}
	job, err := h.Jobs.Read("worker-3")
	if err != nil {
		t.Fatal(err)
	}
	var rec struct {
		RestartSettled *struct{ Cause string } `json:"restart_settled"`
		Results        []seam.ChildResultObservation
	}
	if err = json.Unmarshal(job.Body, &rec); err != nil || rec.RestartSettled == nil || rec.RestartSettled.Cause != "unfinished" ||
		len(rec.Results) != 1 || rec.Results[0].Outcome != seam.OutcomeInterrupted || job.State != jobfiles.StateInterrupted {
		t.Fatalf("worker-3 after the start: %s %+v %v", job.State, rec, err)
	}
	if s.ChildOriginWaiting("worker-3") != 0 {
		t.Fatal("the settled worker still owes its parent something")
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
	raw, err := os.ReadFile(filepath.Join(root, "jobs", "child", string(origin)+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
