package dag

import (
	"bytes"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestDAGReplayRequestRetainsHostAuthority(t *testing.T) {
	cmd := seam.DAGCreateCommand{AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: seam.SurfaceEndpoint{PrincipalID: "p", EndpointID: "one"}}, CommandID: "c", Agent: &seam.DAGAgentSubmission{Actor: seam.LiveControlActor{OperationID: "o", DAG: &seam.DAGWorkerIdentity{ToolCallID: "t"}}}}
	original, err := canonicalDAGCreateRequest(cmd)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Endpoint.EndpointID = "two"
	changed, err := canonicalDAGCreateRequest(cmd)
	if err != nil || bytes.Equal(original, changed) {
		t.Fatalf("endpoint change was not retained: %v", err)
	}
	cmd.Endpoint.EndpointID = "one"
	cmd.Agent.Actor.DAG.ToolCallID = "different"
	changed, err = canonicalDAGCreateRequest(cmd)
	if err != nil || bytes.Equal(original, changed) {
		t.Fatalf("host-only worker identity change was not retained: %v", err)
	}
}

func TestDAGReplayControlRetainsRecoveryIdentity(t *testing.T) {
	cmd := seam.DAGTaskCommand{CommandID: "c", Endpoint: seam.SurfaceEndpoint{PrincipalID: "p"}, Recovery: &seam.WorkerRecoveryInvocation{Actor: seam.LiveControlActor{Origin: seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: seam.SurfaceEndpoint{EndpointID: "original"}}}}}}
	original, err := canonicalDAGControlRequest(cmd)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Recovery.Actor.Origin.Endpoint.EndpointID = "changed"
	changed, err := canonicalDAGControlRequest(cmd)
	if err != nil || bytes.Equal(original, changed) {
		t.Fatalf("recovery origin endpoint change was not retained: %v", err)
	}
	cmd.Recovery.Actor.Origin.Endpoint.EndpointID = "original"
	cmd.FromAgent = true
	changed, err = canonicalDAGControlRequest(cmd)
	if err != nil || bytes.Equal(original, changed) {
		t.Fatalf("host caller change was not retained: %v", err)
	}
}

func TestDAGReplayRequestRefusesLossyOrOversizedIdentity(t *testing.T) {
	cmd := seam.DAGTaskCommand{CommandID: seam.OpaqueID(string([]byte{0xff}))}
	if _, err := canonicalDAGControlRequest(cmd); err == nil {
		t.Fatal("invalid text was silently replaced")
	}
	cmd.CommandID = seam.OpaqueID(strings.Repeat("x", 65<<10))
	if _, err := canonicalDAGControlRequest(cmd); err == nil {
		t.Fatal("oversized identity was accepted")
	}
}
