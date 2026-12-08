package jobs

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A control whose receipt would put the job's file over the file bound is refused by the store with a reply that
// says how big the file would be and what the bound is, so whoever sent it can act on it. The store says only that
// the receipt was not saved: a live stop is issued before this, so whether anything was stopped is its owner's to say
// (jobcontrol's TestLiveStopWhoseReceiptIsOverTheFileBoundSaysSoAndStillStops). The refusal keeps its typed cause,
// and the job is unchanged. On main 067e4c241 this reply was "ERR-JOB-INVALID: reserve job control write failed".
func TestStopOverTheFileBoundRepliesWithItsSizeAndBound(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	admitted, err := s.Admit(ctx, seam.JobStartIntent{Producer: seam.JobProducer{OperationID: "op", ToolCallID: "tool"}})
	if err != nil {
		t.Fatal(err)
	}
	job := admitted.Job
	// Lower the bound to the job file as it stands: it is still read, and the stop's anchor no longer fits.
	stored := jobFileSize(t, root, string(job.JobID))
	defer filestore.SetFileBoundForTest(int(stored))()

	_, err = s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "stop"})
	var bound *filestore.FileBoundError
	if !errors.As(err, &bound) {
		t.Fatalf("stop over the file bound: %v", err)
	}
	if bound.Bound != stored || bound.Bytes <= stored {
		t.Fatalf("typed cause says %d bytes over %d, want over the %d-byte bound", bound.Bytes, bound.Bound, stored)
	}
	var typed *Error
	if !errors.As(err, &typed) || typed.JobErrorCode() != seam.CodeJobInvalid {
		t.Fatalf("stop refusal is not a jobs error with %s: %#v", seam.CodeJobInvalid, err)
	}
	// The bridge replies with err.Error() (internal/bridge/route_jobs.go replyTypedError).
	want := fmt.Sprintf("ERR-JOB-INVALID: this control's receipt would make the job's file %d bytes, over the %d-byte file bound, so the receipt was not saved",
		bound.Bytes, stored)
	if err.Error() != want {
		t.Fatalf("wire message\n got %q\nwant %q", err.Error(), want)
	}
	read, err := s.Get(ctx, job.JobTarget)
	if err != nil {
		t.Fatal(err)
	}
	if read.CancelRequested || read.ControlRevision != job.ControlRevision {
		t.Fatalf("refused stop changed the job: cancel=%v revision=%d", read.CancelRequested, read.ControlRevision)
	}
}

// jobFileSize is the on-disk size of the job's envelope under root.
func jobFileSize(t *testing.T, root, id string) int64 {
	t.Helper()
	var found []string
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() == id+".json" {
			found = append(found, path)
		}
		return nil
	})
	if len(found) != 1 {
		t.Fatalf("job %s envelope files: %v", id, found)
	}
	info, err := os.Stat(found[0])
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}
