package conversation

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestChildProjectionRejectsNewRootAuthorityGeneration(t *testing.T) {
	root := t.TempDir()
	h1, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s1 := NewStore(h1, nil)
	old, err := s1.children()
	if err != nil {
		t.Fatal(err)
	}
	oldID := h1.Jobs.AuthorityID()
	if oldID == "" {
		t.Fatal("missing authority identity")
	}
	if err = h1.Jobs.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = s1.children(); err == nil {
		t.Fatal("closed wrapper reused its old child projection")
	}
	h2, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if h2.Jobs.AuthorityID() == oldID {
		t.Fatal("authority generation did not change after final close")
	}
	s2 := NewStore(h2, nil)
	_, err = s2.children()
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "child_state_authority_changed" {
		t.Fatalf("new generation reused old projection: %v", err)
	}
	childStates.mu.Lock()
	retained := childStates.byRoot[old.root]
	childStates.mu.Unlock()
	if retained != old {
		t.Fatal("unresolved prior projection was discarded")
	}
	otherHomes, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = NewStore(otherHomes, nil).children(); err != nil {
		t.Fatalf("unrelated root was blocked: %v", err)
	}
}

func TestChildStopReadUsesExactStore(t *testing.T) {
	ctx := context.Background()
	origin := seam.NewOpaqueID()
	firstID := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: "resource-one", PrincipalID: "p", ConversationID: "parent-one", StandingAgentID: "agent"}
	secondID := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: "resource-two", PrincipalID: "p", ConversationID: "parent-two", StandingAgentID: "agent"}
	stores := make([]*Store, 0, 2)
	for _, identity := range []seam.WorkProducerIdentity{firstID, secondID} {
		h, err := homes.Open(t.TempDir(), nil)
		if err != nil {
			t.Fatal(err)
		}
		s := NewStore(h, nil)
		if err = s.saveChildOrigin(childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: origin, Producer: identity}}); err != nil {
			t.Fatal(err)
		}
		st, err := s.children()
		if err != nil {
			t.Fatal(err)
		}
		st.mu.Lock()
		st.stops[origin] = seam.ChildStopReceipt{StopID: identity.ResourceID, Producer: identity}
		st.mu.Unlock()
		stores = append(stores, s)
	}
	got, err := readChildStopForIdentity(ctx, stores[0], firstID, origin)
	if err != nil || got == nil || got.StopID != firstID.ResourceID {
		t.Fatalf("wrong root stop: %+v %v", got, err)
	}
	if got, err = readChildStopForIdentity(ctx, stores[1], secondID, origin); err != nil || got == nil || got.StopID != secondID.ResourceID {
		t.Fatalf("other root stop: %+v %v", got, err)
	}
}
