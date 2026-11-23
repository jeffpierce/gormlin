package jobs

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A container job whose completion could not be confirmed is settled all the same, and its
// cause says what is unknown. It used to be refused ("external container completion remains
// unconfirmed"), which left the job running for good.
func TestContainerJobSettlesWithUnconfirmedCompletionAsCause(t *testing.T) {
	h, err := homes.Open(t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	owner := seam.HostProcessIdentity{MachineID: "machine", PID: 7, CreationToken: "token"}
	at := time.Now().UTC()
	for name, record := range map[string]bool{"recorded_on_the_job": true, "offered_by_the_settlement": false} {
		target := seam.JobTarget{JobID: seam.OpaqueID(name), JobAttemptID: "attempt"}
		b := body{Record: seam.JobRecord{JobTarget: target, JobStartIntent: seam.JobStartIntent{Owner: owner}, ReceiptID: "receipt",
			State: seam.JobRunning, ExternalOutcomeUnconfirmed: record, CreatedAt: at, UpdatedAt: at}}
		if err := s.save(b); err != nil {
			t.Fatal(err)
		}
		settled, err := s.Settle(context.Background(), target, owner, seam.JobSettlement{Outcome: seam.JobInterrupted,
			ReasonCode: "owned_cleanup_recovered", Cause: "stop requested", ExternalOutcomeUnconfirmed: !record})
		if err != nil {
			t.Fatalf("%s: settlement refused: %v", name, err)
		}
		if settled.State != seam.JobTerminal || !strings.Contains(settled.Cause, "container's completion was not confirmed") || !strings.Contains(settled.Cause, "stop requested") {
			t.Fatalf("%s: terminal=%v cause=%q", name, settled.State == seam.JobTerminal, settled.Cause)
		}
	}
}
