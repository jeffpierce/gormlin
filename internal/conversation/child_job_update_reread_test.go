package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A child record that another writer changed between this update's read and
// its write is read again and updated as it is now, instead of failing with
// "changed; retry". The update lands once, on the newer record.
func TestChildJobUpdateRereadsARecordChangedUnderIt(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	origin := seam.NewOpaqueID()
	if err = s.saveChildOrigin(childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: origin}}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	interfered := false
	err = s.updateChildJobBodyPrepared(context.Background(), origin, func(rec *childOriginRecord) error {
		calls++
		return nil
	}, func(jobfiles.Job) error {
		if interfered {
			return nil
		}
		interfered = true
		job, readErr := h.Jobs.Read(string(origin))
		if readErr != nil {
			return readErr
		}
		job.Cause = "changed by another writer"
		return h.Jobs.Write(job)
	})
	if err != nil {
		t.Fatalf("update of a record changed under it: %v", err)
	}
	if calls != 2 {
		t.Fatalf("the update was applied %d times, want a second read after the change", calls)
	}
	job, err := h.Jobs.Read(string(origin))
	if err != nil || job.Cause != "changed by another writer" {
		t.Fatalf("the other writer's change was lost: %+v %v", job, err)
	}
}
