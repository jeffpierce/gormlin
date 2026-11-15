package conversation

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestWorkSendSnapshotRetainsHostOnlyInput(t *testing.T) {
	child := &seam.SendCommand{CommandID: "child", Origin: &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: seam.SurfaceEndpoint{PrincipalID: "child-principal"}}}}
	input := seam.SendCommand{Origin: &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: seam.SurfaceEndpoint{PrincipalID: "principal"}}}, InboxBatch: []seam.InboxItem{{Send: child}}}
	frozen, original, err := freezeWorkSend(input)
	if err != nil {
		t.Fatal(err)
	}
	child.Origin.Endpoint.PrincipalID = "changed"
	input.Origin.Endpoint.PrincipalID = "changed"
	if frozen.Origin.Endpoint.PrincipalID != "principal" || frozen.InboxBatch[0].Send.Origin.Endpoint.PrincipalID != "child-principal" {
		t.Fatal("host-only identity was lost or remained mutable")
	}
	_, changed, err := freezeWorkSend(input)
	if err != nil || changed == original {
		t.Fatalf("changed host-only identity was not detected: %v", err)
	}
	child.InboxBatch = []seam.InboxItem{{Send: child}}
	if _, _, err := freezeWorkSend(input); err == nil {
		t.Fatal("cyclic host input was accepted")
	}
}
