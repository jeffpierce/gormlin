package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A send the journal refused before entering its admission releases the batch:
// the marks placed before route selection are cleared and the batch is offered
// to the next gathering.
func TestInboxStartRefusedBeforeAdmissionReleasesBatch(t *testing.T) {
	ctx := context.Background()
	s, target, cmd := inboxStartHoldFixture(t)
	_, hold, err := s.ReserveInboxStart(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	operation := seam.NewOpaqueID()
	if err = hold.BindOperation(operation); err != nil {
		t.Fatal(err)
	}
	if err = hold.MarkPossibleEffect(operation); err != nil {
		t.Fatal(err)
	}
	if err = hold.MarkUncertain(operation); err != nil {
		t.Fatal(err)
	}
	refused, ok := hold.(interface {
		RefusedBeforeAdmission(seam.OpaqueID) error
	})
	if !ok {
		t.Fatal("hold cannot report a refusal before admission")
	}
	if err = refused.RefusedBeforeAdmission(seam.NewOpaqueID()); err == nil {
		t.Fatal("a different operation cleared the hold")
	}
	if err = refused.RefusedBeforeAdmission(operation); err != nil {
		t.Fatalf("refusal before admission: %v", err)
	}
	if err = hold.ReleaseBeforeEffect(); err != nil {
		t.Fatalf("release after refusal: %v", err)
	}
	item, ok := s.ReadInboxItem(cmd.InboxItems[0])
	if !ok || item.State != seam.InboxStatePending || item.Cause != "" {
		t.Fatalf("released item: %+v", item)
	}
	if items, err := s.PrepareInboxStart(ctx, target.ConversationID); err != nil || len(items) != 2 {
		t.Fatalf("batch was not offered again: %d %v", len(items), err)
	}
}

// Once the journal entered the admission the batch may have an owner, so the
// refusal path leaves the hold in place.
func TestInboxStartEnteredAdmissionIsNotReleasedAsRefused(t *testing.T) {
	ctx := context.Background()
	s, target, cmd := inboxStartHoldFixture(t)
	holdCtx, hold, err := s.ReserveInboxStart(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	operation := seam.NewOpaqueID()
	if err = hold.BindOperation(operation); err != nil {
		t.Fatal(err)
	}
	if err = s.claimInboxStart(holdCtx, cmd, operation); err != nil {
		t.Fatal(err)
	}
	refused := hold.(interface {
		RefusedBeforeAdmission(seam.OpaqueID) error
	})
	if err = refused.RefusedBeforeAdmission(operation); err == nil {
		t.Fatal("a claimed batch was released as refused")
	}
	if err = markInboxStartEntered(holdCtx, target.ConversationID, operation); err != nil {
		t.Fatal(err)
	}
	if err = refused.RefusedBeforeAdmission(operation); err == nil {
		t.Fatal("an entered admission was released as refused")
	}
}

func TestCommandRefusedBeforeAdmissionEndsWithoutUncertainty(t *testing.T) {
	id, operation := seam.NewOpaqueID(), seam.NewOpaqueID()
	claim, err := reserveOwnedCommand(commandOwnerDispatch, id, map[string]string{"command": string(id)})
	if err != nil {
		t.Fatal(err)
	}
	if err = claim.MarkPossibleEffect(operation); err != nil {
		t.Fatal(err)
	}
	if err = claim.RefusedBeforeAdmission(seam.NewOpaqueID()); err == nil {
		t.Fatal("a different operation cleared the command")
	}
	if err = claim.RefusedBeforeAdmission(operation); err != nil {
		t.Fatal(err)
	}
	if got := claim.EffectState(operation); got != "no_effect" {
		t.Fatalf("effect state = %q", got)
	}
	claim.Finish(false)
	pendingCommands.Lock()
	_, held := pendingCommands.entries[id]
	pendingCommands.Unlock()
	if held {
		t.Fatal("refused command stayed reserved")
	}
}
