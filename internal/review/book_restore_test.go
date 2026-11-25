package review

import (
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A refused admission puts back exactly what the touched runs held (read from their files), leaves other runs'
// rows alone, keeps proposal sequences, and drops rows it added, including a first proposal of a run with no file.
func TestRefusedAdmissionRestoresTouchedRuns(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	jobs := jobfiles.New(files, quiet())
	for _, run := range []string{"run1", "run2", "run3"} {
		if err := jobs.Write(jobfiles.Job{ID: run, Kind: "dag", State: jobfiles.StateDone}); err != nil {
			t.Fatal(err)
		}
	}
	bk := newBook(jobs, quiet())
	add := func(id, run string) *proposalRow {
		row := &proposalRow{Principal: "p", OriginKind: "worker_proposal", Proposal: Proposal{ID: seam.OpaqueID(id), RunID: seam.OpaqueID(run), State: "proposed", Revision: 1}}
		bk.addProposal(row)
		return row
	}
	if err := bk.locked(func() error {
		add("a", "run1")
		add("b", "run2")
		add("c", "run1")
		_, err := bk.addAction(actionRow{Task: "t1", Command: "c1", Principal: "p", ProposalID: "a", Action: "approve", State: "queued"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	other := bk.proposals[1]
	refused := errors.New("refused")
	try := func(fn func()) {
		t.Helper()
		if err := bk.admit(func() error { fn(); return refused }); !errors.Is(err, refused) {
			t.Fatalf("admit = %v", err)
		}
	}
	try(func() {
		row, _ := bk.proposal("c", "")
		bk.move(row, "approved")
		bk.setAction(bk.actions[0], "running", "", "")
		add("d", "run1")
		_, _ = bk.addAction(actionRow{Task: "t2", Command: "c2", Principal: "p", ProposalID: "c", Action: "approve", State: "queued"})
	})
	try(func() { // two runs: refused by the one-run rule, both put back
		row, _ := bk.proposal("a", "")
		bk.move(row, "rejected")
		bk.move(other, "rejected")
	})
	try(func() { add("e", "run3") }) // run3 has no review file yet
	if len(bk.proposals) != 3 || len(bk.actions) != 1 || bk.seq != 3 || len(bk.dirty) != 0 {
		t.Fatalf("rows after refusals: %d proposals, %d actions, seq %d, dirty %v", len(bk.proposals), len(bk.actions), bk.seq, bk.dirty)
	}
	for i, want := range []string{"a", "b", "c"} {
		p := bk.proposals[i]
		if string(p.Proposal.ID) != want || p.Seq != int64(i+1) || p.Proposal.State != "proposed" || p.Proposal.Revision != 1 {
			t.Fatalf("proposal %d = %s seq %d state %s rev %d", i, p.Proposal.ID, p.Seq, p.Proposal.State, p.Proposal.Revision)
		}
	}
	if bk.actions[0].State != "queued" {
		t.Fatalf("action state = %s", bk.actions[0].State)
	}
	if other.Proposal.State != "rejected" || bk.proposals[1] == other {
		t.Fatal("run2's row was not replaced by the one read from its file")
	}
}
