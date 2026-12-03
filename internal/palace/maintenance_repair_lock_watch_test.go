package palace

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type seedStreakSource struct {
	ProjectionSource
	seed func()
}

func (s *seedStreakSource) AcquireView(ctx context.Context, database string) (View, error) {
	view, err := s.ProjectionSource.AcquireView(ctx, database)
	if err != nil {
		return nil, err
	}
	return &seedStreakView{View: view, seed: s.seed}, nil
}

type seedStreakView struct {
	View
	seed func()
}

func (v *seedStreakView) Release() {
	v.View.Release()
	v.seed()
}

// A repair's Store lock hold is reported to the lock watch as
// op=maintenance_repair: a warned streak, quiet for a minute, is seeded just
// before the apply step; the repair's release must end it and name the repair.
func TestRepairHoldIsObservedByLockWatch(t *testing.T) {
	f := newMaintenanceFixture(t)
	f.memory("", "body whose first words become the subject")
	var logs syncBuffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	f.store.log = log
	f.service.source = &seedStreakSource{ProjectionSource: f.store, seed: func() {
		past := time.Now().Add(-time.Minute)
		for i := 0; i < 3; i++ {
			f.store.lockWatch.observeAt(log, "index_persist_run", "main", 3*time.Second, past)
		}
	}}
	if _, err := f.service.RepairPalace(f.ctx, seam.PalaceMaintenanceRepairRequest{
		Database: "main", Action: seam.PalaceMaintenanceActionRepairSubjects}); err != nil {
		t.Fatal(err)
	}
	if out := logs.String(); !strings.Contains(out, "palace store lock streak ended") || !strings.Contains(out, "ended_by=maintenance_repair database=main") {
		t.Fatalf("watch did not see the repair hold:\n%s", out)
	}
}
