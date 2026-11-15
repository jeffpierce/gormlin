package jobfiles

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

func TestOwnerOperationInvalidatesDeleteVerification(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(files, nil)
	if err = s.Write(Job{ID: "one", Kind: "command", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	job, _, err := s.ReadRetained("one")
	if err != nil {
		t.Fatal(err)
	}
	verification, err := s.BeginDeleteVerification(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	finish, err := s.BeginOwnerOperation(context.Background(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.BeginDeleteVerification(job.ID); err == nil {
		t.Fatal("active owner was ignored")
	}
	finish()
	finish() // completion is safe to call twice
	if _, err = verification.Commit(job, "operator"); err == nil || !strings.Contains(err.Error(), "owner work changed") {
		t.Fatalf("completed owner did not invalidate snapshot: %v", err)
	}
	verification.Cancel() // consumed snapshot is safe to cancel
	if _, _, err = s.ReadRetained(job.ID); err != nil {
		t.Fatalf("job lost on stale proof: %v", err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = s.BeginOwnerOperation(cancelled, job.ID); err == nil {
		t.Fatal("cancelled admission was registered")
	}
}
