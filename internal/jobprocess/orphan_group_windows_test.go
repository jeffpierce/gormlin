//go:build windows

package jobprocess

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/hostprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The recorded root is gone. The group cannot outlive the host that created
// it, so the orphan is decided here instead of being held forever.
func TestKillOrphanDecidesAGoneRoot(t *testing.T) {
	ctx := context.Background()
	machine, err := hostprocess.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	gone := seam.HostProcessIdentity{MachineID: machine.MachineID, PID: 0x7ffffff1, CreationToken: "13300000000000000"}
	outcome, err := KillOrphan(ctx, gone)
	if err != nil {
		t.Fatalf("a gone root was left unresolved: %v", err)
	}
	if !outcome.Ended || outcome.Killed || outcome.Cause != "group_ended_by_owner_job_close" {
		t.Fatalf("outcome %+v does not decide the group's end", outcome)
	}
}

// A root that is still running is not decided: the caller holds it with this
// cause, and nothing is killed here.
func TestKillOrphanLeavesALiveRootUndecided(t *testing.T) {
	ctx := context.Background()
	live, err := hostprocess.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := KillOrphan(ctx, live)
	if err == nil {
		t.Fatalf("a live root was decided: %+v", outcome)
	}
	var reason interface{ OrphanRecoveryReason() string }
	if !errors.As(err, &reason) || reason.OrphanRecoveryReason() != "root_alive_after_owner_exit" {
		t.Fatalf("cause %v does not name the live root", err)
	}
	if outcome.Ended || outcome.Killed {
		t.Fatalf("outcome %+v claims an ending for a live root", outcome)
	}
}
