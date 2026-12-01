package palace

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type mutateAfterPlanSource struct {
	ProjectionSource
	store  *Store
	ctx    context.Context
	target int64
	other  int64
	once   sync.Once
}

func (s *mutateAfterPlanSource) AcquireView(ctx context.Context, database string) (View, error) {
	view, err := s.ProjectionSource.AcquireView(ctx, database)
	if err != nil {
		return nil, err
	}
	return &mutateAfterPlanView{View: view, afterRelease: func() {
		s.once.Do(func() {
			_, err := s.store.MutateMemory(s.ctx, seam.PalaceMemoryMutation{CommandID: "mutate-repair-target",
				Database: "main", Action: "save", Memory: seam.PalaceMemory{ID: s.target, MemoryType: "note", Subject: "authored during repair"},
				KeepContent: true, KeepKeywords: true, KeepTags: true, KeepFoundational: true})
			if err != nil {
				panic(err)
			}
			strength := 1.0
			_, err = s.store.MutateGraph(s.ctx, seam.PalaceGraphMutation{CommandID: "move-repair-graph",
				Database: "main", Action: seam.PalaceGraphLink, SourceID: s.other, TargetID: s.target,
				RelationType: "references", Strength: &strength})
			if err != nil {
				panic(err)
			}
		})
	}}, nil
}

type mutateAfterPlanView struct {
	View
	afterRelease func()
}

func (v *mutateAfterPlanView) Release() {
	v.View.Release()
	v.afterRelease()
}

func TestRepairRouteKeepsPerTargetFenceAfterSnapshotMoves(t *testing.T) {
	f := newMaintenanceFixture(t)
	target := f.memory("", "body to repair")
	other := f.memory("other", "other memory")
	var logs bytes.Buffer
	f.service.log = slog.New(slog.NewTextHandler(&logs, nil))
	f.service.source = &mutateAfterPlanSource{ProjectionSource: f.store, store: f.store, ctx: f.ctx, target: target, other: other}

	receipt, err := f.service.RepairPalace(f.ctx, seam.PalaceMaintenanceRepairRequest{
		Database: "main", Action: seam.PalaceMaintenanceActionRepairSubjects, IDs: []int64{target},
	})
	if err != nil {
		t.Fatalf("repair route refused after unrelated snapshot movement: %v", err)
	}
	if receipt.Outcome != seam.PalaceMaintenanceOutcomeApplied || receipt.Stale != 1 || receipt.Repaired != 0 ||
		len(receipt.Targets) != 1 || receipt.Targets[0].Disposition != seam.PalaceMaintenanceDispositionStale {
		t.Fatalf("repair receipt = %+v, want a successful stale-target skip", receipt)
	}
	stored, err := f.store.Get(f.ctx, "main", target)
	if err != nil || stored.Subject != "authored during repair" {
		t.Fatalf("concurrent subject was overwritten: %+v, %v", stored, err)
	}
	if !strings.Contains(logs.String(), "cause=snapshot_graph_revision_changed") || !strings.Contains(logs.String(), "receipt=true") {
		t.Fatalf("snapshot movement receipt is missing: %s", logs.String())
	}
}
