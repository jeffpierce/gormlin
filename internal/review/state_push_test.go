package review

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// reviewSink records review pushes and whether each arrived with the book unlocked.
type reviewSink struct {
	mu       sync.Mutex
	book     *book
	runs     []string
	underLck int
}

func (s *reviewSink) Changed(topic seam.StateTopic, scope string, _ int64) {
	if topic != seam.StateTopicReview {
		return
	}
	free := s.book.mu.TryLock()
	if free {
		s.book.mu.Unlock()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runs = append(s.runs, scope)
	if !free {
		s.underLck++
	}
}

func (s *reviewSink) take() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.runs
	s.runs = nil
	return out
}

// Every write of a run's review rows pushes review, scoped by that run and after
// the book's lock is released: a published change and a state change (a
// rejection, a landing's step). A read pushes nothing, and another run's write
// never names this run.
func TestReviewWritesPushTheRun(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	jobs := jobfiles.New(files, nil)
	for _, run := range []string{"run1", "run2"} {
		if err := jobs.Write(jobfiles.Job{ID: run, Kind: "dag", State: jobfiles.StateDone}); err != nil {
			t.Fatal(err)
		}
	}
	store := &Store{book: newBook(jobs, quiet()), log: quiet()}
	sink := &reviewSink{book: store.book}
	store.SetStateChangeSink(sink)
	publish := func(id seam.OpaqueID, run seam.OpaqueID) {
		t.Helper()
		if err := store.book.admit(func() error {
			store.book.addProposal(&proposalRow{Principal: "p", OriginKind: "worker_proposal",
				Proposal: Proposal{ID: id, RunID: run, State: "proposed", Revision: 1, Snapshot: Snapshot{Digest: "d-" + string(id)}}})
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	endpoint := seam.SurfaceEndpoint{PrincipalID: "p"}

	publish("prop1", "run1")
	if got := sink.take(); !slices.Equal(got, []string{"run1"}) {
		t.Fatalf("published change pushed %v, want [run1]", got)
	}
	publish("prop2", "run2")
	if got := sink.take(); !slices.Equal(got, []string{"run2"}) {
		t.Fatalf("another run's change pushed %v, want [run2]", got)
	}
	if _, err := store.Query(context.Background(), endpoint, seam.ReviewQuery{Action: "list", RunID: "run1"}); err != nil {
		t.Fatal(err)
	}
	if got := sink.take(); len(got) != 0 {
		t.Fatalf("a list read pushed %v", got)
	}

	host := &Host{Store: store}
	reject := seam.ReviewCommand{CommandID: "c1", ProposalID: "prop1", Revision: 1, Digest: "d-prop1", Action: "reject", Reason: "not this"}
	if receipt, err := host.Command(context.Background(), endpoint, reject); err != nil || receipt.State != "rejected" {
		t.Fatalf("reject receipt %+v err %v", receipt, err)
	}
	if got := sink.take(); len(got) == 0 || slices.ContainsFunc(got, func(run string) bool { return run != "run1" }) {
		t.Fatalf("rejection pushed %v, want run1 only", got)
	}
	if err := store.book.with(func() error {
		row, e := store.book.proposal("prop2", "")
		if e == nil {
			store.book.move(row, "landing")
		}
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if got := sink.take(); !slices.Equal(got, []string{"run2"}) {
		t.Fatalf("a landing step pushed %v, want [run2]", got)
	}
	if sink.underLck != 0 {
		t.Fatalf("%d pushes arrived with the book locked", sink.underLck)
	}
}
