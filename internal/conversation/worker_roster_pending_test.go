package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPendingCaptureScopesRosterAcrossSameRootStores(t *testing.T) {
	ctx := context.Background()
	owners := []seam.WorkProducerIdentity{rosterOwner("p", "a", "parent-a"), rosterOwner("p", "b", "parent-b")}
	s, h := rosterPrincipalFixture(t, owners)
	state, err := s.children()
	if err != nil {
		t.Fatal(err)
	}
	peerHomes, err := homes.Open(h.Files.Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	peer := NewStore(peerHomes, nil)
	other, err := peer.children()
	if err != nil || other != state {
		t.Fatalf("peer state: %p %p %v", state, other, err)
	}
	root, err := s.childCapturePendingRoot()
	if err != nil {
		t.Fatal(err)
	}
	origin := rosterFixtureID(t, 0)
	job, err := h.Jobs.Read(string(origin))
	if err != nil {
		t.Fatal(err)
	}
	_, command, observation, _, next := pendingCaptureFixture("roster")
	command.ChildWorkOriginID = origin
	observation.ChildWorkOriginID, observation.Producer = origin, owners[0]
	next = job
	lease, err := reservePendingChildCapture(root, owners[0], command, observation, job, next, true)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.release()
	if _, _, err = peer.childOrigin(origin); err == nil {
		t.Fatal("uncertain origin appeared current")
	}
	if _, ok, err := peer.childOrigin(rosterFixtureID(t, 1)); err != nil || !ok {
		t.Fatalf("unrelated origin: %v %v", ok, err)
	}
	// Newest first: the unrelated child (created after the pending one) is the first page.
	page, err := s.ReadWorkerRoster(ctx, "p", "", "", 1)
	if err != nil || len(page.Rows) != 1 || page.Rows[0].WorkOriginID != rosterFixtureID(t, 1) || page.Rows[0].State == seam.WorkerRosterUnavailable || page.NextCursor == "" {
		t.Fatalf("unrelated page: %+v %v", page, err)
	}
	page, err = s.ReadWorkerRoster(ctx, "p", "", page.NextCursor, 1)
	if err != nil || len(page.Rows) != 1 || page.Rows[0].WorkOriginID != origin || page.Rows[0].State != seam.WorkerRosterUnavailable || page.Rows[0].Error == nil {
		t.Fatalf("pending page: %+v %v", page, err)
	}
	lease.release()
	page, err = s.ReadWorkerRoster(ctx, "p", "", "", 1)
	if err != nil || len(page.Rows) != 1 || page.Rows[0].State == seam.WorkerRosterUnavailable {
		t.Fatalf("settled page: %+v %v", page, err)
	}
}
