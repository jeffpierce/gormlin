package jobfiles

import (
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

type sidecarDecoder func([]byte) error

func (decode sidecarDecoder) UnmarshalJSON(data []byte) error { return decode(data) }

// A job's review sidecar follows the job file through archive, unarchive and
// delete, and is written beside the job wherever the job file lives.
func TestReviewSidecarFollowsItsJobThroughTheLifecycle(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(files, nil)
	t.Cleanup(func() { _ = s.Close() }) // its index is written in the background
	if err := s.WriteSidecar("run1", ReviewExt, map[string]int{"n": 1}); err == nil {
		t.Fatal("sidecar written for a job with no job file")
	}
	if err := s.Write(Job{ID: "run1", Kind: "dag", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	if err := s.WriteSidecar("run1", ReviewExt, map[string]int{"n": 1}); err != nil {
		t.Fatal(err)
	}
	if ids, _ := s.ListSidecars(ReviewExt); len(ids) != 1 || ids[0] != "run1" {
		t.Fatalf("active review sidecars = %v", ids)
	}
	if err := s.Archive("run1"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(files.Root() + "/" + s.archivedHome("dag", "run1") + "/run1.review"); err != nil {
		t.Fatalf("review sidecar did not archive with its job: %v", err)
	}
	if ids, _ := s.ListSidecars(ReviewExt); len(ids) != 0 {
		t.Fatalf("archived review sidecar still listed as active: %v", ids)
	}
	if err := s.WriteSidecar("run1", ReviewExt, map[string]int{"n": 2}); err != nil {
		t.Fatal(err)
	}
	var review map[string]int
	decode := sidecarDecoder(func(data []byte) error {
		if !s.mu.TryLock() {
			return errors.New("sidecar decoded with the jobs-home mutex held")
		}
		s.mu.Unlock()
		return json.Unmarshal(data, &review)
	})
	if err := s.ReadSidecar("run1", ReviewExt, &decode); err != nil || review["n"] != 2 {
		t.Fatalf("archived review decoded outside the jobs-home mutex = %v, %v", review, err)
	}
	if _, err := os.Stat(files.Root() + "/jobs/dag/run1.review"); !IsMissing(err) {
		t.Fatalf("write after archive landed in the active folder: %v", err)
	}
	if err := s.Unarchive("run1"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("run1", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(files.Root() + "/jobs/dag/run1.review"); !IsMissing(err) {
		t.Fatalf("review sidecar survived delete: %v", err)
	}
}
