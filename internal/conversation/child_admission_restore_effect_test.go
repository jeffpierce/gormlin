package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// restoreChildAssignment says what it wrote: a created assignment is
// committed, also when this process already holds a different live copy of
// that origin (the live copy is kept; the two are not compared). Real job
// store.
func TestRestoreReportsTheAssignmentItWrote(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	parent := seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: "parent"}
	child := seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: "child"}
	producer := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: seam.NewOpaqueID(), ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
	record := func() childOriginRecord {
		return childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: seam.NewOpaqueID(), Producer: producer, Child: child, Destination: parent}}
	}
	fresh := record()
	if wrote, err := s.restoreChildAssignment(ctx, fresh); err != nil || wrote != seam.EffectCommitted {
		t.Fatalf("fresh restore: wrote=%s err=%v", wrote, err)
	}
	// The assignment is created on disk while the live copy in this process
	// differs: the restore succeeds, reports its write and keeps the live copy.
	conflicted := record()
	st, err := s.children()
	if err != nil {
		t.Fatal(err)
	}
	other := conflicted
	other.Admission.ReceiptID = seam.NewOpaqueID()
	st.mu.Lock()
	st.origins[conflicted.Admission.WorkOriginID] = other
	st.mu.Unlock()
	t.Cleanup(func() {
		st.mu.Lock()
		delete(st.origins, conflicted.Admission.WorkOriginID)
		st.mu.Unlock()
	})
	wrote, err := s.restoreChildAssignment(ctx, conflicted)
	if err != nil || wrote != seam.EffectCommitted {
		t.Fatalf("restore beside a different live copy: wrote=%s err=%v", wrote, err)
	}
	if _, _, readErr := h.Jobs.ReadRetained(string(conflicted.Admission.WorkOriginID)); readErr != nil {
		t.Fatalf("created assignment is not on disk: %v", readErr)
	}
	st.mu.Lock()
	kept := st.origins[conflicted.Admission.WorkOriginID].Admission.ReceiptID
	st.mu.Unlock()
	if kept != other.Admission.ReceiptID {
		t.Fatalf("restore replaced the live copy: receipt %s, want %s", kept, other.Admission.ReceiptID)
	}
}
