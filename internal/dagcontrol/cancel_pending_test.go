package dagcontrol

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type cancelStopObserver struct {
	stops          atomic.Int32
	panicAfterStop bool
	onStop         func()
	onCapture      func()
}

func (*cancelStopObserver) Enabled(context.Context, slog.Level) bool { return true }
func (o *cancelStopObserver) WithAttrs([]slog.Attr) slog.Handler     { return o }
func (o *cancelStopObserver) WithGroup(string) slog.Handler          { return o }
func (o *cancelStopObserver) Handle(_ context.Context, record slog.Record) error {
	if record.Message == "conversation.child.stop_created" {
		o.stops.Add(1)
		if o.onStop != nil {
			o.onStop()
		}
		if o.panicAfterStop {
			panic("synthetic stop observer panic")
		}
	}
	if record.Message == "conversation.child.result_captured" && o.onCapture != nil {
		o.onCapture()
	}
	return nil
}

// The jobs are synthetic retained evidence; the controller, DAG producer,
// child Stop, capture, and response writer are their actual production owners.
func cancelControllerFixture(t *testing.T, panicAfterStop bool) (*Service, *homes.Homes, dag.CancelWork, *cancelStopObserver) {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	observer := &cancelStopObserver{panicAfterStop: panicAfterStop}
	conv := conversation.NewStore(h, slog.New(observer))
	if err = conv.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	route, err := conv.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	parent := route.Target
	work := dag.CancelWork{RunID: seam.NewOpaqueID(), TaskID: seam.NewOpaqueID(), AttemptID: seam.NewOpaqueID(), WorkOriginID: seam.NewOpaqueID(), CommandID: seam.NewOpaqueID()}
	identity := seam.WorkProducerIdentity{Kind: seam.DAGRunWorkProducerKind, ResourceID: work.RunID, PrincipalID: "principal", StandingAgentID: parent.StandingAgentID, ConversationID: parent.ConversationID}
	created := time.Now().UTC()
	childCommand := seam.ChildCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, Source: parent, Destination: parent, ChildStandingAgentID: parent.StandingAgentID, ExpectedConfigRevision: 1, Input: seam.TextContent("synthetic child"), Upstream: &seam.UpstreamWorkCoordinate{RunID: work.RunID, TaskID: work.TaskID, AttemptID: work.AttemptID}}
	admission := seam.ChildAdmission{SchemaVersion: seam.ChildAdmissionSchema, WorkOriginID: work.WorkOriginID, CommandID: childCommand.CommandID, OperationID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(), Producer: identity, ProducerRevision: 1, Source: parent, Destination: parent, Child: parent, Upstream: childCommand.Upstream, CreatedAt: created}
	childBody, err := json.Marshal(map[string]any{"admission": admission, "command": childCommand})
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Write(jobfiles.Job{ID: string(work.WorkOriginID), Kind: "child", State: jobfiles.StateRunning, Owner: jobfiles.Owner{ConversationID: string(parent.ConversationID), StandingAgentID: string(parent.StandingAgentID)}, CreatedAt: created, Body: childBody}); err != nil {
		t.Fatal(err)
	}
	runBody, err := json.Marshal(map[string]any{"run_id": work.RunID, "sequence": 1, "principal": identity.PrincipalID, "parent": parent, "definition_digest": "synthetic", "definition": map[string]any{}, "title": "synthetic", "state": "running", "revision": 1, "created_at": created.Format(time.RFC3339Nano), "tasks": []any{map[string]any{"id": work.TaskID, "key": "task", "state": "running", "current_attempt": work.AttemptID, "attempts": []any{map[string]any{"id": work.AttemptID, "ordinal": 1, "state": "running", "work_origin_id": work.WorkOriginID}}}}, "cancels": []any{map[string]any{"command_id": work.CommandID, "task_id": work.TaskID, "attempt_id": work.AttemptID, "work_origin_id": work.WorkOriginID}}})
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Write(jobfiles.Job{ID: string(work.RunID), Kind: "dag", Title: "synthetic", State: jobfiles.StateRunning, Owner: jobfiles.Owner{ConversationID: string(parent.ConversationID), StandingAgentID: string(parent.StandingAgentID)}, CreatedAt: created, Body: runBody}); err != nil {
		t.Fatal(err)
	}
	dagStore, err := dag.NewStore(dag.StoreConfig{Homes: h, Conversations: conv, Configuration: config.NewAuthority(config.Config{}, nil), Lifetime: ctx})
	if err != nil {
		t.Fatal(err)
	}
	msg := message.New(message.Config{})
	t.Cleanup(msg.Close)
	lifetime, cancel := context.WithCancel(ctx)
	s := &Service{cfg: Config{Store: dagStore, Conversations: conv, Messages: msg, Logger: slog.Default()}, ctx: lifetime, cancel: cancel, producerOwner: dag.NewCancelActionProducerOwner(), done: make(chan struct{}), wake: make(chan struct{}, 1), holds: make(map[seam.OpaqueID]holdState)}
	t.Cleanup(func() { cancel(); s.producerOwner.Close() })
	return s, h, work, observer
}

type cancelPanicSink struct{}

func (cancelPanicSink) Changed(seam.StateTopic, string, int64) {
	pcs := make([]uintptr, 24)
	n := runtime.Callers(2, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	for {
		frame, more := frames.Next()
		if strings.HasSuffix(frame.Function, "(*Store).RecordCancelResponse") {
			panic("synthetic response observer panic")
		}
		if !more {
			return
		}
	}
}

func TestCancelControllerResponseObserverPanicDoesNotRepeatEffects(t *testing.T) {
	s, h, work, observer := cancelControllerFixture(t, false)
	observer.onCapture = func() { h.Jobs.SetStateChangeSink(cancelPanicSink{}) }
	func() {
		defer func() {
			if got := recover(); got != "synthetic response observer panic" {
				t.Fatalf("panic = %v", got)
			}
		}()
		_ = s.cancelOne(context.Background(), work)
	}()
	h.Jobs.SetStateChangeSink(nil)
	for i := 0; i < 3; i++ {
		s.runPendingCancel()
	}
	if err := s.cancelOne(context.Background(), work); err == nil {
		t.Fatal("unacknowledged response was reported complete")
	}
	if got := observer.stops.Load(); got != 1 {
		t.Fatalf("Stop was repeated: %d", got)
	}
	job, err := h.Jobs.Read(string(work.RunID))
	if err != nil {
		t.Fatal(err)
	}
	var run struct {
		Cancels []struct {
			Response string `json:"response"`
		} `json:"cancels"`
	}
	if err = json.Unmarshal(job.Body, &run); err != nil || len(run.Cancels) != 1 || run.Cancels[0].Response != "stopped_before_admission" {
		t.Fatalf("written response = %+v, %v", run.Cancels, err)
	}
}

func TestCancelControllerShutdownDuringStopKeepsOriginalAction(t *testing.T) {
	s, _, work, observer := cancelControllerFixture(t, false)
	entered, release := make(chan struct{}), make(chan struct{})
	observer.onStop = func() { close(entered); <-release }
	go s.loop()
	s.notify()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the actual Stop did not reach its observer")
	}
	scanDone := make(chan error, 1)
	go func() { _, _, err := s.cfg.Store.ScanRuns(context.Background(), 0, 25); scanDone <- err }()
	select {
	case err := <-scanDone:
		if err != nil {
			close(release)
			t.Fatalf("independent run scan: %v", err)
		}
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("the blocked callback prevented the next catalog scan")
	}
	closed := make(chan struct{})
	go func() { s.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("shutdown waited for a callback that ignored cancellation")
	}
	close(release)
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for s.cancelWorkers.Load() != 0 {
		select {
		case <-tick.C:
		case <-deadline.C:
			t.Fatal("the original worker did not release its claim")
		}
	}
	if err := s.cancelOne(context.Background(), work); err == nil {
		t.Fatal("the invalidated original producer was silently rebound")
	}
	if got := observer.stops.Load(); got != 1 {
		t.Fatalf("Stop was repeated after shutdown: %d", got)
	}
}

func TestCancelControllerRealStopCaptureAndTombstone(t *testing.T) {
	s, h, work, observer := cancelControllerFixture(t, false)
	peerStore, err := dag.NewStore(dag.StoreConfig{Homes: h, Conversations: s.cfg.Conversations, Configuration: config.NewAuthority(config.Config{}, nil), Lifetime: context.Background()})
	if err != nil {
		t.Fatal(err)
	}
	if pending, err := peerStore.PendingCancels(context.Background(), work.RunID); err != nil || len(pending) != 1 {
		t.Fatalf("load peer's original pending projection: %v %v", pending, err)
	}
	if err := s.cancelOne(context.Background(), work); err != nil {
		t.Fatal(err)
	}
	if err := s.cancelOne(context.Background(), work); err != nil {
		t.Fatal(err)
	}
	s.runPendingCancel()
	peer := &Service{cfg: Config{Store: peerStore, Conversations: s.cfg.Conversations, Messages: s.cfg.Messages, Logger: slog.Default()}, ctx: context.Background(), producerOwner: dag.NewCancelActionProducerOwner()}
	defer peer.producerOwner.Close()
	if err := peer.cancelPending(context.Background(), work.RunID); err == nil {
		t.Fatal("a stale peer projection was allowed to advance")
	}
	if got := observer.stops.Load(); got != 1 {
		t.Fatalf("Stop effect count = %d", got)
	}
	job, err := h.Jobs.Read(string(work.RunID))
	if err != nil {
		t.Fatal(err)
	}
	var run struct {
		Cancels []struct {
			Response string `json:"response"`
		} `json:"cancels"`
	}
	if err = json.Unmarshal(job.Body, &run); err != nil || len(run.Cancels) != 1 || run.Cancels[0].Response != "stopped_before_admission" {
		t.Fatalf("saved response = %+v, %v", run.Cancels, err)
	}
	child, err := h.Jobs.Read(string(work.WorkOriginID))
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Results []seam.ChildResultObservation `json:"results"`
	}
	if err = json.Unmarshal(child.Body, &body); err != nil || len(body.Results) != 1 {
		t.Fatalf("captured results = %d, %v", len(body.Results), err)
	}
}

func TestCancelControllerPanicAfterStopRemainsUnknown(t *testing.T) {
	s, h, work, observer := cancelControllerFixture(t, true)
	func() {
		defer func() {
			if got := recover(); got != "synthetic stop observer panic" {
				t.Fatalf("panic = %v", got)
			}
		}()
		_ = s.cancelOne(context.Background(), work)
	}()
	for i := 0; i < 3; i++ {
		s.runPendingCancel()
	}
	if err := s.cancelOne(context.Background(), work); err == nil {
		t.Fatal("unknown Stop was reported complete")
	}
	if got := observer.stops.Load(); got != 1 {
		t.Fatalf("Stop was repeated: %d", got)
	}
	child, err := h.Jobs.Read(string(work.WorkOriginID))
	if err != nil {
		t.Fatal(err)
	}
	if child.State != jobfiles.StateCancelled {
		t.Fatal(fmt.Errorf("Stop assignment state = %s", child.State))
	}
}
