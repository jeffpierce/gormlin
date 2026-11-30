package review

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Reject ends a proposed changeset exactly once; worktree cleanup is deferred
// to the host-startup sweep.
func TestRejectEndsProposalWithoutRunningCleanup(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	jobs := jobfiles.New(files, nil)
	if err := jobs.Write(jobfiles.Job{ID: "run1", Kind: "dag", State: jobfiles.StateDone}); err != nil {
		t.Fatal(err)
	}
	store := &Store{book: newBook(jobs, quiet()), log: quiet()}
	store.book.addProposal(&proposalRow{Principal: "p", OriginKind: "worker_proposal",
		Proposal: Proposal{ID: "prop1", RunID: "run1", State: "proposed", Revision: 1, Snapshot: Snapshot{Digest: "d1"}}})
	host := &Host{Store: store}
	endpoint := seam.SurfaceEndpoint{PrincipalID: "p"}
	cmd := seam.ReviewCommand{CommandID: "c1", ProposalID: "prop1", Revision: 1, Digest: "d1", Action: "reject", Reason: "wrong approach"}
	receipt, err := host.Command(context.Background(), endpoint, cmd)
	if err != nil || receipt.State != "rejected" || receipt.Error != "" {
		t.Fatalf("receipt %+v err %v", receipt, err)
	}
	got, _ := store.Read(context.Background(), endpoint, "prop1")
	if got.State != "rejected" || got.Revision != 2 {
		t.Fatalf("state %q revision %d", got.State, got.Revision)
	}
	if again, err := host.Command(context.Background(), endpoint, cmd); err != nil || again.State != "rejected" {
		t.Fatalf("replay %+v err %v", again, err)
	}
	cmd.CommandID, cmd.Revision = "c2", 2
	if _, err := host.Command(context.Background(), endpoint, cmd); err == nil {
		t.Fatal("a rejected proposal was rejected again")
	}
	cmd.CommandID, cmd.Reason = "c3", "\xff"
	if _, err := host.Command(context.Background(), endpoint, cmd); err == nil {
		t.Fatal("invalid UTF-8 reason accepted")
	}
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }
