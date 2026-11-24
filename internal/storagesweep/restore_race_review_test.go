package storagesweep

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/joblifecycle"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestOrdinarySweepKeepsAJobRestoredAfterItsAgeCheck(t *testing.T) {
	e := newEnv(t)
	life := joblifecycle.New(e.jobs, e.sw.cfg.Log)
	if err := life.Register("command", e.cmd); err != nil {
		t.Fatal(err)
	}
	e.sw.cfg.Lifecycle = life
	const id = "restored-during-check"
	waiter := &seam.JobWaiter{State: seam.JobWaiterTerminal, TransferCommandID: "transfer"}
	delivery := &seam.JobResultOutboxRecord{State: seam.JobResultEnrolled}
	e.write(id, "command", jobfiles.StateDone, e.commandBody(id, waiter, delivery))
	e.advance(25 * time.Hour)

	// The parent result check runs after the hot envelope's age check.
	// Complete a manual archive and restore before the sweep resumes.
	var restored bool
	if err := e.cmd.InstallResultObserver(func(context.Context, seam.OpaqueID, string) (bool, error) {
		if !restored {
			if err := life.Archive(id, "person"); err != nil {
				return false, fmt.Errorf("manual archive: %w", err)
			}
			if err := life.Unarchive(id, "person"); err != nil {
				return false, fmt.Errorf("manual restore: %w", err)
			}
			restored = true
		}
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}

	reply := e.sweep()
	if !restored {
		t.Fatalf("manual restore did not complete during the check: %+v", reply)
	}
	if !e.hot(id) || e.archived(id) {
		t.Fatalf("ordinary sweep reversed a manual restore: hot=%v archived=%v", e.hot(id), e.archived(id))
	}
}
