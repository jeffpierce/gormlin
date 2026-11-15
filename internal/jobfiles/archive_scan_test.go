package jobfiles

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

func TestArchiveScanRejectsConcurrentReplacement(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(files, nil)
	if err = s.Write(Job{ID: "one", Kind: "child", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	if err = s.Archive("one"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := s.ScanArchived(context.Background(), func(job Job, itemErr error) error {
			if itemErr != nil {
				return itemErr
			}
			job.Title = "changed while scanning"
			return s.Write(job)
		})
		done <- err
	}()
	select {
	case err = <-done:
		if !errors.Is(err, ErrArchiveChanged) {
			t.Fatalf("changed archive accepted: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("visitor ran under placement lock")
	}
}
