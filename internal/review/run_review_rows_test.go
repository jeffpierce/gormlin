package review

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type topicSink struct {
	mu     sync.Mutex
	topics []seam.StateTopic
}

func (s *topicSink) Changed(topic seam.StateTopic, _ string, _ int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.topics = append(s.topics, topic)
}

func (s *topicSink) saw(topic seam.StateTopic) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, got := range s.topics {
		if got == topic {
			return true
		}
	}
	return false
}

// A review write moves the change count and pushes the DAG views' marker, and
// the run's catalog read carries manifests without file bytes or diff lines.
func TestRunReviewCountsChangesAndPushesThem(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	jobs := jobfiles.New(files, nil)
	if err := jobs.Write(jobfiles.Job{ID: "run1", Kind: "dag", State: jobfiles.StateDone}); err != nil {
		t.Fatal(err)
	}
	sink := &topicSink{}
	jobs.SetStateChangeSink(sink)
	store := &Store{book: newBook(jobs, quiet()), log: quiet()}
	content := []byte("secret file body\n")
	store.book.addProposal(&proposalRow{Principal: "p", OriginKind: "worker_proposal", Proposal: Proposal{ID: "prop1", RunID: "run1", State: "proposed", Revision: 1,
		Snapshot: Snapshot{Digest: "d1", Repository: "/repo", Files: []FileChange{{Path: "a.go", After: FileImage{Exists: true, SHA256: "s", Content: content},
			Diff: FileDiff{Path: "a.go", Added: 1, Lines: []DiffLine{{Kind: "added", Text: "secret diff line"}}}}}}}})
	ctx := context.Background()
	rows, err := store.RunReview(ctx, "p", "run1")
	if err != nil || len(rows.Proposals) != 1 {
		t.Fatalf("rows %+v err %v", rows, err)
	}
	if raw := rows.Proposals[0].SnapshotJSON; strings.Contains(raw, "secret") || !strings.Contains(raw, `"sha256":"s"`) || !strings.Contains(raw, `"a.go"`) {
		t.Fatalf("catalog manifest carried file bytes or lost the manifest: %s", raw)
	}
	if !sink.saw(seam.StateTopicDAG) {
		t.Fatal("writing the run's review file pushed no DAG marker")
	}
	before := store.ReviewChanges()
	if rows.Changes != before {
		t.Fatalf("rows read at count %d, store reports %d", rows.Changes, before)
	}
	if again, _ := store.RunReview(ctx, "p", "run1"); again.Changes != before || store.ReviewChanges() != before {
		t.Fatalf("a read moved the change count: %d -> %d", before, store.ReviewChanges())
	}
	host := &Host{Store: store}
	cmd := seam.ReviewCommand{CommandID: "c1", ProposalID: "prop1", Revision: 1, Digest: "d1", Action: "reject", Reason: "not this"}
	if receipt, err := host.Command(ctx, seam.SurfaceEndpoint{PrincipalID: "p"}, cmd); err != nil || receipt.State != "rejected" {
		t.Fatalf("receipt %+v err %v", receipt, err)
	}
	after, _ := store.RunReview(ctx, "p", "run1")
	if store.ReviewChanges() == before || after.Proposals[0].State != "rejected" || len(after.Actions) == 0 {
		t.Fatalf("reject: count %d -> %d, state %q, actions %d", before, store.ReviewChanges(), after.Proposals[0].State, len(after.Actions))
	}
	kept := store.book.proposals[0].Proposal.Snapshot.Files[0]
	if string(kept.After.Content) != string(content) || len(kept.Diff.Lines) != 1 {
		t.Fatal("the catalog read took the file bytes or diff lines out of the book itself")
	}
}
