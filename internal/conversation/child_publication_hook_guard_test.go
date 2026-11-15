package conversation

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestUnconfirmedQuietWriteHoldsExactReceipt(t *testing.T) {
	st := &childState{}
	rec := childQuietResult{ChildWorkOriginID: "child", ResultID: "result", ReceiptID: "receipt"}
	observation := seam.ChildResultObservation{ResultID: rec.ResultID, Parent: seam.ConversationCoordinate{ConversationID: "parent"}}
	if err := holdQuietPublication(st, nil, seam.WorkProducerIdentity{}, seam.ChildResultPublishCommand{ResultID: rec.ResultID}, observation, rec); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { releaseQuietPublication(st, rec.ResultID) })
	if finish, err := beginChildPublication(st, rec.ResultID); err == nil {
		finish()
		t.Fatal("uncertain quiet write permitted a second publication")
	}
	childPublicationOwners.Lock()
	saved := childPublicationOwners.quietPending[childPublicationOwnerKey{state: st, result: rec.ResultID}]
	childPublicationOwners.Unlock()
	if saved.rec.ReceiptID != rec.ReceiptID || saved.rec.ChildWorkOriginID != rec.ChildWorkOriginID {
		t.Fatalf("uncertain quiet receipt changed: %+v", saved)
	}
	attempt := jobfiles.Job{ID: "child", Body: []byte(`{"quiet":"original"}`)}
	if err := prepareQuietAttempt(st, rec.ResultID, attempt); err != nil {
		t.Fatal(err)
	}
	attempt.Body[0] = 'X'
	command := seam.ChildResultPublishCommand{ResultID: rec.ResultID}
	obs := observation
	pending, err := pendingQuietForRetry(st, nil, seam.WorkProducerIdentity{}, command, obs)
	if err != nil || pending == nil || string(pending.attempt.Body) != `{"quiet":"original"}` {
		t.Fatalf("prepared envelope was not retained exactly: %+v %v", pending, err)
	}
	command.CommandID = "changed"
	if _, err := pendingQuietForRetry(st, nil, seam.WorkProducerIdentity{}, command, obs); err == nil {
		t.Fatal("changed request matched the pending publication")
	}
	if err := checkQuietPublicationOrigin(st, rec.ChildWorkOriginID); err == nil {
		t.Fatal("a later result could omit the uncertain quiet disposition")
	}
	if err := checkQuietPublicationOrigin(st, "another-child"); err != nil {
		t.Fatalf("unrelated child was held: %v", err)
	}
	if err := checkQuietDescendants(st, map[seam.OpaqueID]bool{"parent": true}); err == nil {
		t.Fatal("known pending descendant could be counted as non-quiet")
	}
	if err := checkQuietDescendants(st, map[seam.OpaqueID]bool{"unrelated-parent": true}); err != nil {
		t.Fatalf("unrelated parent was held: %v", err)
	}
	finish, err := beginChildPublication(st, seam.OpaqueID("unrelated"))
	if err != nil {
		t.Fatalf("unrelated result held: %v", err)
	}
	finish()
}

func TestQuietCommandSnapshotPreservesHostEndpoint(t *testing.T) {
	cmd := seam.ChildResultPublishCommand{ResultID: "result", CommandID: "command", ExpectedConfigRevision: 7,
		OriginalAttachment: &seam.AttachmentCoordinate{AttachmentID: "attachment", AttachmentRevision: 4, ConversationID: "parent", Endpoint: seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal", HostID: "host"}}}
	raw, err := freezeQuietPublicationCommand(cmd)
	if err != nil {
		t.Fatal(err)
	}
	cmd.OriginalAttachment.Endpoint.PrincipalID = "changed"
	var saved canonicalChildPublication
	if err = json.Unmarshal(raw, &saved); err != nil || saved.ExpectedConfigRevision != 7 || saved.OriginalAttachment == nil || saved.OriginalAttachment.Endpoint.PrincipalID != "principal" || saved.OriginalAttachment.Endpoint.HostID != "host" {
		t.Fatalf("frozen host-only endpoint changed: %+v %v", saved.OriginalAttachment, err)
	}
}
