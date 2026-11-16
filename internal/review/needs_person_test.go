package review

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ownerStore holds one task's proposed change of run1, which conversation c1
// started; the conversation's access level is the one given.
func ownerStore(t *testing.T, tier seam.PermissionTier, log *slog.Logger) *Store {
	t.Helper()
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	jobs := jobfiles.New(files, nil)
	if err := jobs.Write(jobfiles.Job{ID: "run1", Kind: "dag", State: jobfiles.StateRunning}); err != nil {
		t.Fatal(err)
	}
	store := &Store{book: newBook(jobs, quiet()), log: log}
	store.book.addProposal(&proposalRow{Principal: "p", OriginKind: "worker_proposal", Proposal: Proposal{ID: "prop1", RunID: "run1", TaskID: "task1",
		AttemptID: "attempt1", State: "proposed", Revision: 1, Snapshot: Snapshot{Digest: "d1", Repository: "/repo",
			Files: []FileChange{{Path: "a.go", After: FileImage{Exists: true, SHA256: "s"}, Diff: FileDiff{Path: "a.go", Added: 1}}}}}})
	settings := seam.GeneralSettings{DefaultPermissionTier: seam.PermissionTierProject,
		ConversationPermissionTiers: map[string]seam.PermissionTier{"c1": tier}}
	store.SetRunOwnerTier(func(_ context.Context, run seam.OpaqueID) (seam.ResolvedPermissionTier, error) {
		if run != "run1" {
			t.Fatalf("owner read for run %q", run)
		}
		return seam.ResolveConfiguredPermissionTier(settings, "c1", "agent1", seam.ConfigRevisionInt(7))
	})
	return store
}

// readNeedsPerson reads the change the way the review route does: the run's
// list and the change's own detail, through the host.
func readNeedsPerson(t *testing.T, store *Store) (listed, detail bool) {
	t.Helper()
	ctx, endpoint, host := context.Background(), seam.SurfaceEndpoint{PrincipalID: "p"}, &Host{Store: store}
	list, err := host.Query(ctx, endpoint, seam.ReviewQuery{Action: "list", RunID: "run1"})
	if err != nil || len(list.Proposals) != 1 {
		t.Fatalf("list %+v err %v", list, err)
	}
	one, err := host.Query(ctx, endpoint, seam.ReviewQuery{Action: "proposal", ProposalID: "prop1"})
	if err != nil || one.Proposal == nil {
		t.Fatalf("detail %+v err %v", one, err)
	}
	return list.Proposals[0].NeedsPerson, one.Proposal.NeedsPerson
}

// Under Full access a task's proposed change is not reported as needing the
// person, by the list and the detail read alike, and the decision is written
// once as a receipt naming the run, task, proposal and access level.
func TestFullAccessOwnerProposalDoesNotNeedThePerson(t *testing.T) {
	var out bytes.Buffer
	store := ownerStore(t, seam.PermissionTierFull, slog.New(slog.NewTextHandler(&out, nil)))
	listed, detail := readNeedsPerson(t, store)
	if listed || detail {
		t.Fatalf("needs_person under Full access: list %v, detail %v", listed, detail)
	}
	readNeedsPerson(t, store)
	logged := out.String()
	if n := strings.Count(logged, "review proposal does not need approval"); n != 1 {
		t.Fatalf("the decision was written %d times, want once:\n%s", n, logged)
	}
	for _, want := range []string{"receipt=true", "run_id=run1", "task_id=task1", "proposal_id=prop1", "access_level=full", "config_revision=7", "level=INFO"} {
		if !strings.Contains(logged, want) {
			t.Fatalf("receipt lacks %s:\n%s", want, logged)
		}
	}
	t.Log(strings.TrimSpace(logged))
}

// Below Full access the same change still needs the person.
func TestProjectAccessOwnerProposalStillNeedsThePerson(t *testing.T) {
	store := ownerStore(t, seam.PermissionTierProject, quiet())
	listed, detail := readNeedsPerson(t, store)
	if !listed || !detail {
		t.Fatalf("needs_person under Project access: list %v, detail %v", listed, detail)
	}
}
