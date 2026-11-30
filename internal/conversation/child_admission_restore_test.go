package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"runtime"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func resetArchivedChildProjection(t *testing.T, s *Store, origin seam.OpaqueID) {
	t.Helper()
	root, err := s.childCapturePendingRoot()
	if err != nil {
		t.Fatal(err)
	}
	childStates.mu.Lock()
	state := childStates.byRoot[root]
	delete(childStates.byRoot, root)
	for store, candidate := range childStates.byStore {
		if candidate == state {
			delete(childStates.byStore, store)
		}
	}
	childStates.mu.Unlock()
	forgetWorkOrigin(origin)
}

func TestArchivedChildRestorePreservesExactFacts(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	parent := seam.ConversationCoordinate{ConversationID: "parent", StandingAgentID: "agent", HeadID: "parent-head", Generation: 1}
	child := seam.ConversationCoordinate{ConversationID: "child", StandingAgentID: "worker", HeadID: "child-head", Generation: 1}
	identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: "resource", ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
	binding := seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary, CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "payer"}
	cmd := seam.ChildCreateCommand{CommandID: "command", ProducerRevision: 1, ExpectedConfigRevision: 1, Source: parent, Destination: parent, ChildStandingAgentID: child.StandingAgentID, Binding: binding}
	admission := seam.ChildAdmission{SchemaVersion: seam.ChildAdmissionSchema, WorkOriginID: "origin", CommandID: cmd.CommandID, OperationID: "operation", ReceiptID: "receipt", Producer: identity, ProducerRevision: 1, Source: parent, Destination: parent, Child: child, Binding: binding, CreatedAt: time.Now().UTC()}
	result := seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: "result", ReceiptID: "result-receipt", ResultSequence: 1, ChildWorkOriginID: admission.WorkOriginID, Producer: identity, Child: child, Parent: parent, Outcome: seam.OutcomeCompleted, Source: seam.ChildResultSource{Kind: childSourceConversation, OperationID: "source-op", ReceiptID: "source-receipt"}}
	refusal := seam.ChildResultCaptureRefusal{SchemaVersion: seam.ChildResultCaptureRefusalSchema, RefusalID: "refusal", CommandID: "refusal-command", Sequence: 1, ChildWorkOriginID: admission.WorkOriginID, ParentConversationID: parent.ConversationID, Child: child, Parent: parent, Source: seam.ChildResultSource{Kind: childSourceConversation, OperationID: "bad-op", ReceiptID: "bad-receipt"}, Decision: "refused_terminal", Code: seam.CodeProtocolUnqualified, CauseType: "source_invalid", Cause: "source invalid", CreatedAt: time.Now().UTC()}
	rec := childOriginRecord{Admission: admission, Command: canonicalChildCommandFrom(cmd), Results: []seam.ChildResultObservation{result}, CaptureRefusals: []seam.ChildResultCaptureRefusal{refusal}, Delivery: &seam.WorkExecutionEnroll{WorkOriginID: admission.WorkOriginID, ProducerRevision: 1}}
	if err := s.saveChildOrigin(rec); err != nil {
		t.Fatal(err)
	}
	s.settleChildJob(admission.WorkOriginID, "done", "")
	if err := h.Jobs.Archive(string(admission.WorkOriginID)); err != nil {
		t.Fatal(err)
	}
	// A second Store in this process shares the projection. Reset this test's
	// root explicitly to model the fresh process whose cold restore is tested.
	resetArchivedChildProjection(t, s, admission.WorkOriginID)
	archivedJob, _, err := h.Jobs.ReadRetained(string(admission.WorkOriginID))
	if err != nil {
		t.Fatal(err)
	}
	path, err := h.Files.Path(jobfiles.KindArchiveMonthFolder("child", jobfiles.JobArchiveMonth(archivedJob, time.Now())) + "/origin.json")
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	reopenedHomes, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	reopened := NewStore(reopenedHomes, nil)
	producer, err := reopened.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.children(); err != nil {
		t.Fatal(err)
	}
	childJobMu.Lock()
	restoreDone := make(chan error, 1)
	go func() {
		_, err := reopened.RestoreRetainedChildOrigin(ctx, producer, cmd, admission)
		restoreDone <- err
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		verification, verifyErr := reopenedHomes.Jobs.BeginDeleteVerification(string(admission.WorkOriginID))
		if verifyErr != nil {
			break
		}
		verification.Cancel()
		if time.Now().After(deadline) {
			childJobMu.Unlock()
			restoreErr := <-restoreDone
			t.Fatalf("restore never registered its owner operation: %v", restoreErr)
		}
		runtime.Gosched()
	}
	childJobMu.Unlock()
	if err := <-restoreDone; err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("retained bytes changed: %v", err)
	}
	ids, err := reopened.WorkChildResultIDs(identity, admission.WorkOriginID)
	if err != nil || len(ids) != 1 || ids[0] != result.ResultID {
		t.Fatalf("recovery result ids %v: %v", ids, err)
	}
	observed, err := reopened.ReadChildResult(ctx, producer, result.ResultID)
	if err != nil || !reflect.DeepEqual(observed, result) {
		t.Fatalf("recovery result %+v: %v", observed, err)
	}
	origins, err := reopened.childOriginList()
	if err != nil || len(origins) != 0 {
		t.Fatalf("archived child entered active roster: %v %v", origins, err)
	}
	pending, err := reopened.ReadPendingChildResults(ctx, producer, 0, 25)
	if err != nil || len(pending.Results) != 0 {
		t.Fatalf("archived result entered automatic delivery: %+v %v", pending, err)
	}
	_, err = reopened.StopUnadmittedChild(ctx, producer, seam.ChildStopCommand{CommandID: "stop", ChildWorkOriginID: admission.WorkOriginID, ProducerRevision: 1})
	var stopped seam.TypedError
	if !errors.As(err, &stopped) || stopped.UnderlyingCause.Type != "child_archived_recovery" {
		t.Fatalf("archived child control did not report its placement: %v", err)
	}
	changed := cmd
	changed.Title = "different"
	if _, err := reopened.RestoreRetainedChildOrigin(ctx, producer, changed, admission); err == nil {
		t.Fatal("different retained command accepted")
	}
	after, err = os.ReadFile(path)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("conflicting restore changed bytes: %v", err)
	}
	for _, kind := range []string{"duplicate_id", "duplicate_sequence"} {
		t.Run(kind, func(t *testing.T) {
			job, _, err := reopenedHomes.Jobs.ReadRetained(string(admission.WorkOriginID))
			if err != nil {
				t.Fatal(err)
			}
			var damaged childOriginRecord
			if err := json.Unmarshal(job.Body, &damaged); err != nil {
				t.Fatal(err)
			}
			duplicate := refusal
			if kind == "duplicate_id" {
				duplicate.Sequence++
			} else {
				duplicate.RefusalID = "other-refusal"
			}
			damaged.CaptureRefusals = []seam.ChildResultCaptureRefusal{refusal, duplicate}
			job.Body, err = json.Marshal(damaged)
			if err != nil {
				t.Fatal(err)
			}
			if err := reopenedHomes.Jobs.Write(job); err != nil {
				t.Fatal(err)
			}
			badBytes, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			resetArchivedChildProjection(t, reopened, admission.WorkOriginID)
			coldHomes, err := homes.Open(root, nil)
			if err != nil {
				t.Fatal(err)
			}
			cold := NewStore(coldHomes, nil)
			coldProducer, err := cold.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			if _, err := cold.RestoreRetainedChildOrigin(ctx, coldProducer, cmd, admission); err == nil {
				t.Fatal("duplicated refusal fact was adopted")
			}
			if _, err := cold.ReadChildResult(ctx, coldProducer, result.ResultID); err == nil {
				t.Fatal("result was partially projected after invalid failure facts")
			}
			got, err := os.ReadFile(path)
			if err != nil || !reflect.DeepEqual(got, badBytes) {
				t.Fatalf("invalid evidence changed: %v", err)
			}
		})
	}
}
