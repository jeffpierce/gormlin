package jobfiles

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func chargeGuardJob(t *testing.T, id string, coverage *seam.JobOutputCoverage) Job {
	t.Helper()
	target := seam.JobTarget{JobID: seam.OpaqueID(id), JobAttemptID: "attempt"}
	if coverage != nil {
		coverage.JobTarget = target
	}
	raw, err := json.Marshal(struct {
		Record seam.JobRecord `json:"record"`
	}{Record: seam.JobRecord{JobTarget: target, Output: coverage}})
	if err != nil {
		t.Fatal(err)
	}
	return Job{ID: id, Kind: "command", State: StateDone, Body: raw}
}

func TestDeletePreservesChargedAndUnverifiedOutput(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := New(files, nil)
	defer store.Close()
	cases := []struct {
		id           string
		coverage     *seam.JobOutputCoverage
		archive, log bool
	}{
		{"charged", &seam.JobOutputCoverage{Closed: true, ReservedBytes: 7, ReservedChunks: 1}, false, false},
		{"archived", &seam.JobOutputCoverage{Closed: true, ReservedChunks: 1}, true, false},
		{"unknown", &seam.JobOutputCoverage{Closed: true, UnobservedTail: true}, false, false},
		{"open", &seam.JobOutputCoverage{}, false, false},
		{"invalid", &seam.JobOutputCoverage{Closed: true, RetainedBytes: 1}, false, false},
		{"unaccounted-log", nil, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			job := chargeGuardJob(t, tc.id, tc.coverage)
			if err := store.Write(job); err != nil {
				t.Fatal(err)
			}
			if tc.log {
				if err := files.WriteJSON(Folder+"/"+tc.id+LogExt, "evidence"); err != nil {
					t.Fatal(err)
				}
			}
			if tc.archive {
				if err := store.Archive(tc.id); err != nil {
					t.Fatal(err)
				}
			}
			retained, archived, err := store.ReadRetained(tc.id)
			if err != nil {
				t.Fatal(err)
			}
			if err = store.DeleteIfUnchanged(retained, "operator"); err == nil || !strings.Contains(err.Error(), "quota evidence") {
				t.Fatalf("output charge not held: %v", err)
			}
			after, isArchived, err := store.ReadRetained(tc.id)
			if err != nil || isArchived != archived || string(after.Body) != string(retained.Body) {
				t.Fatalf("evidence changed: %+v %v", after, err)
			}
		})
	}
}

func TestDeleteAllowsVerifiedZeroChargeAndPreservesOrphanLog(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := New(files, nil)
	defer store.Close()
	job := chargeGuardJob(t, "zero", &seam.JobOutputCoverage{Closed: true, DrainComplete: true})
	if err = store.Write(job); err != nil {
		t.Fatal(err)
	}
	if err = store.Delete(job.ID, "operator"); err != nil {
		t.Fatalf("verified zero charge refused: %v", err)
	}
	if err = files.WriteJSON(Folder+"/orphan"+LogExt, "evidence"); err != nil {
		t.Fatal(err)
	}
	if err = files.WriteJSON(Folder+"/orphan"+ReviewExt, "other"); err != nil {
		t.Fatal(err)
	}
	if err = store.DeleteOrphanSidecars("orphan", "operator"); err == nil || !strings.Contains(err.Error(), "orphan output log") {
		t.Fatalf("orphan output not held: %v", err)
	}
	for _, ext := range []string{LogExt, ReviewExt} {
		var retained string
		if err = files.ReadJSON(Folder+"/orphan"+ext, &retained); err != nil {
			t.Fatalf("orphan evidence %s removed: %v", ext, err)
		}
	}
}
