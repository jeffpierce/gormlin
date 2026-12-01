package palace

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/palacemaintenance"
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

	arguments, err := json.Marshal(map[string]any{"action": "repair", "database": "main",
		"repair_action": seam.PalaceMaintenanceActionRepairSubjects, "ids": []int64{target}})
	if err != nil {
		t.Fatal(err)
	}
	result, err := palacemaintenance.Handler(f.service)(f.ctx, tools.ToolCall{
		Name: palacemaintenance.FamilyName, Arguments: arguments,
	})
	if err != nil || result.IsError {
		t.Fatalf("repair handler refused after unrelated snapshot movement: result=%+v err=%v", result, err)
	}
	var rendered struct {
		Receipt seam.PalaceMaintenanceRepairReceipt `json:"receipt"`
	}
	if err := json.Unmarshal([]byte(result.Content), &rendered); err != nil {
		t.Fatalf("decode repair receipt: %v; %s", err, result.Content)
	}
	receipt := rendered.Receipt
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
