package storagesweep

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

func TestOrdinarySweepKeepsAJobRestoredAfterItsAgeCheck(t *testing.T) {
	e := newEnv(t)
	const id = "restored-during-check"
	e.write(id, "command", jobfiles.StateDone, e.commandBody(id, nil, nil))
	e.advance(25 * time.Hour)
	e.sw.cfg.Jobs = staleList{Jobs: e.jobs, after: func(string) {
		if err := e.life.Service.Archive(id, "person"); err != nil {
			t.Error(err)
			return
		}
		if err := e.life.Service.Unarchive(id, "person"); err != nil {
			t.Error(err)
		}
	}}
	reply := e.sweep()
	if skipped(kindRow(t, reply, "command"), "recently_restored") != 1 {
		t.Fatalf("restore refusal missing: %+v", reply)
	}
	if !e.hot(id) || e.archived(id) {
		t.Fatalf("the sweep deleted a command job a person had just restored: hot=%v archived=%v", e.hot(id), e.archived(id))
	}
}
