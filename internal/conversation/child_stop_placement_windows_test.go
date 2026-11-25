package conversation

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A read-sharing handle denies replacement while still allowing Stop to read
// the original assignment. Releasing it permits the exact receipt to retry.
func TestChildStopWriteFailureRetainsReceiptAndRetries(t *testing.T) {
	s, _, producer, origin := childStopPlacementFixture(t, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	path, err := s.homes.Files.Path(filepath.Join(jobfiles.KindFolder(childJobKind), string(origin)+".json"))
	if err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if handle != 0 {
			windows.CloseHandle(handle)
		}
	}()
	command := seam.ChildStopCommand{CommandID: "stop", ChildWorkOriginID: origin, ProducerRevision: 1}
	reply, err := s.StopUnadmittedChild(context.Background(), producer, command)
	if err == nil || reply.Disposition != "" || !strings.Contains(err.Error(), "settlement could not be verified") {
		t.Fatalf("failed replacement reported success: %+v %v", reply, err)
	}
	job, _, err := s.homes.Jobs.ReadRetained(string(origin))
	if err != nil || job.State != jobfiles.StateDone {
		t.Fatalf("failed replacement changed saved state: %+v %v", job, err)
	}
	st, err := s.children()
	if err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	saved, found := st.stops[origin]
	st.mu.Unlock()
	if !found || saved.StopID == "" {
		t.Fatal("failed write lost the first Stop receipt")
	}
	if err = windows.CloseHandle(handle); err != nil {
		t.Fatal(err)
	}
	handle = 0
	reply, err = s.StopUnadmittedChild(context.Background(), producer, command)
	if err != nil || reply.Stop == nil || reply.Stop.StopID != saved.StopID || reply.Stop.ReceiptID != saved.ReceiptID {
		t.Fatalf("retry did not settle the first receipt: %+v %v", reply, err)
	}
	job, _, err = s.homes.Jobs.ReadRetained(string(origin))
	if err != nil || job.State != jobfiles.StateCancelled {
		t.Fatalf("retry did not write cancellation: %+v %v", job, err)
	}
}
