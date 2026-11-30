package dag

import (
	"context"
	"log/slog"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAdmissionRetainsDetachedPlanAndChild(t *testing.T) {
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{homes: h, log: slog.Default()}
	run := &runDoc{RunID: "run", State: "running", CreatedAt: now(), Tasks: []*taskDoc{{ID: "task", Current: "attempt"}}}
	if err = s.persist(run); err != nil {
		t.Fatal(err)
	}
	s.reg = registry{loaded: true, runs: map[seam.OpaqueID]*runDoc{"run": run}}
	level := 2
	plan := taskAdmissionPlan{Ordinal: 1, Level: &level, Dependencies: []seam.DAGDependencyRef{{TaskID: "upstream"}}, Command: seam.ChildCreateCommand{
		CommandID: "command", Upstream: &seam.UpstreamWorkCoordinate{RunID: "run", TaskID: "task", AttemptID: "attempt"},
		OriginalAttachment: &seam.AttachmentCoordinate{Endpoint: seam.SurfaceEndpoint{HostID: "host"}},
		Input:              seam.Content{Blocks: []seam.ContentBlock{{Text: "original", HostPromptMetadata: true, Data: []byte(`{"x":1}`)}}},
	}}
	retained, err := detachAdmissionPlan(plan)
	if err != nil {
		t.Fatal(err)
	}
	wt := &worktreeDoc{Path: "original-path", Branch: "branch", State: "active"}
	ownedWT := *wt
	if err = s.admissionMutate(context.Background(), "run", func(r *runDoc) error {
		r.task("task").Attempts = append(r.task("task").Attempts, retainedAdmissionAttempt("attempt", retained, &ownedWT))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	plan.Command.Input.Blocks[0].Data[2] = 'z'
	plan.Command.Input.Blocks[0].HostPromptMetadata = false
	plan.Command.OriginalAttachment.Endpoint.HostID = "changed"
	plan.Dependencies[0].TaskID, level, wt.Path = "changed", 9, "changed"
	s.mu.Lock()
	a := s.reg.runs["run"].task("task").Attempts[0]
	if string(a.AdmissionPending.Input.Blocks[0].Data) != `{"x":1}` || !a.AdmissionPending.Input.Blocks[0].HostPromptMetadata || a.AdmissionPending.OriginalAttachment.Endpoint.HostID != "host" || a.Deps[0].TaskID != "upstream" || *a.Level != 2 || a.Worktree.Path != "original-path" {
		s.mu.Unlock()
		t.Fatal("caller changed retained admission")
	}
	s.mu.Unlock()
	child := seam.ChildAdmission{WorkOriginID: "origin", ReceiptID: "receipt", Upstream: &seam.UpstreamWorkCoordinate{RunID: "run"}, Attachment: &seam.ConversationAttachment{AttachmentID: "attachment"}, RouteModel: &seam.RouteModelCoordinate{Capabilities: &seam.ModelCapabilities{InputModalities: []string{"text"}}}}
	if err = s.retainAdmittedChild(context.Background(), "run", "task", "attempt", child); err != nil {
		t.Fatal(err)
	}
	child.Upstream.RunID, child.Attachment.AttachmentID, child.RouteModel.Capabilities.InputModalities[0] = "changed", "changed", "changed"
	s.mu.Lock()
	current := s.reg.runs["run"].task("task").Attempts[0]
	if current.AdmissionPending.OriginalAttachment == nil || current.AdmissionPending.OriginalAttachment.Endpoint.HostID != "host" || !current.AdmissionPending.Input.Blocks[0].HostPromptMetadata {
		s.mu.Unlock()
		t.Fatal("later child-retention write lost pending host fields")
	}
	stored := current.Admission
	if stored.Upstream.RunID != "run" || stored.Attachment.AttachmentID != "attachment" || stored.RouteModel.Capabilities.InputModalities[0] != "text" {
		s.mu.Unlock()
		t.Fatal("callback changed retained child")
	}
	s.mu.Unlock()
}

func TestDetachedChildPreservesEmptyCapabilityCollections(t *testing.T) {
	child := seam.ChildAdmission{RouteModel: &seam.RouteModelCoordinate{Capabilities: &seam.ModelCapabilities{
		InputModalities: []string{}, Effort: &seam.ModelEffortCapability{Levels: map[string]seam.ModelCapabilitySupport{}},
		Thinking: &seam.ModelThinkingCapability{Types: map[string]seam.ModelCapabilitySupport{}, Values: []seam.ModelThinkingValue{}},
	}}}
	copy := detachChildAdmission(child)
	if !reflect.DeepEqual(child, copy) {
		t.Fatalf("child identity changed: %#v", copy)
	}
}

func TestRetryReceiptWriterDoesNotShareCallerOrResponse(t *testing.T) {
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{homes: h, log: slog.Default()}
	run := &runDoc{RunID: "run", State: "running", CreatedAt: now(), Tasks: []*taskDoc{{ID: "task", Attempts: []*attemptDoc{{ID: "new"}}}}}
	if err = s.persist(run); err != nil {
		t.Fatal(err)
	}
	s.reg = registry{loaded: true, runs: map[seam.OpaqueID]*runDoc{"run": run}}
	inv := &seam.WorkerRecoveryInvocation{Actor: seam.LiveControlActor{DAG: &seam.DAGWorkerIdentity{OperationID: "worker", ConfigRevision: seam.ConfigRevisionString("revision")}}, Call: seam.ToolCall{Arguments: []byte(`{"action":"retry"}`)}}
	cmd := seam.DAGTaskCommand{RunID: "run", TaskID: "task"}
	receipts, err := detachRetryReceipt(&seam.DAGNativeAbandonRetryReceipt{Recovery: inv, SourceAttemptID: "old", SourceOperationID: "source", AbandonReceiptID: "receipt", AcknowledgeUnknownOutcome: true})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.recordRetryReceipt(context.Background(), cmd, "new", "old", receipts); err != nil {
		t.Fatal(err)
	}
	inv.Actor.DAG.OperationID = "caller-changed"
	inv.Call.Arguments[2] = 'x'
	receipts.returnedNative.Recovery.Actor.DAG.OperationID = "response-changed"
	receipts.returnedNative.Recovery.Call.Arguments[2] = 'y'
	s.mu.Lock()
	stored := s.reg.runs["run"].task("task").Attempts[0].NativeRetry.Recovery
	if stored.Actor.DAG.OperationID != "worker" || string(stored.Call.Arguments) != `{"action":"retry"}` {
		s.mu.Unlock()
		t.Fatal("caller or response changed retained retry")
	}
	s.mu.Unlock()
}
