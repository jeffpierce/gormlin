package dag

import (
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestLiveRunSnapshotPreservesNativeRetryAndChildAuthority(t *testing.T) {
	invocation := &seam.WorkerRecoveryInvocation{Actor: seam.LiveControlActor{
		DAG: &seam.DAGWorkerIdentity{OperationID: "worker-op", ConfigRevision: seam.ConfigRevisionString("original")},
	}, Call: seam.ToolCall{Name: "worker_recovery", Arguments: []byte(`{"action":"retry"}`)}}
	retry := nativeRetryReceipt(seam.DAGTaskCommand{Recovery: invocation, ExpectedAttemptID: "attempt", ExpectedSourceOperationID: "op", NativeAbandonReceiptID: "receipt", AcknowledgeUnknownOutcome: true})
	if retry == nil {
		t.Fatal("native retry fixture did not qualify")
	}
	command := &seam.ChildCreateCommand{OriginalAttachment: &seam.AttachmentCoordinate{AttachmentID: "attachment", Endpoint: seam.SurfaceEndpoint{HostID: "host"}}, Input: seam.Content{Blocks: []seam.ContentBlock{{Text: "original", HostPromptMetadata: true, Data: []byte(`{"value":1}`)}}}}
	run := &runDoc{RunID: "run", CreatedAt: now(), Tasks: []*taskDoc{{ID: "task", Attempts: []*attemptDoc{{ID: "attempt", AdmissionPending: command, NativeRetry: retry}}}}}
	charge, err := measureLiveRun(run, 1<<20)
	if err != nil || charge <= 0 {
		t.Fatalf("measure: %d %v", charge, err)
	}
	copy, err := cloneLiveRun(run)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(run, copy) {
		t.Fatal("copy lost live identity")
	}
	command.OriginalAttachment.Endpoint.HostID = "changed"
	command.Input.Blocks[0].HostPromptMetadata = false
	command.Input.Blocks[0].Data[2] = 'X'
	invocation.Actor.DAG.OperationID = "changed"
	invocation.Call.Arguments[2] = 'X'
	got := copy.Tasks[0].Attempts[0]
	if got.AdmissionPending.OriginalAttachment.Endpoint.HostID != "host" || !got.AdmissionPending.Input.Blocks[0].HostPromptMetadata || string(got.AdmissionPending.Input.Blocks[0].Data) != `{"value":1}` || got.NativeRetry.Recovery.Actor.DAG.OperationID != "worker-op" || string(got.NativeRetry.Recovery.Call.Arguments) != `{"action":"retry"}` {
		t.Fatal("source mutation changed retained live snapshot")
	}
	if _, err := measureLiveRun(run, charge-1); err == nil {
		t.Fatal("undersized budget accepted")
	}
}
