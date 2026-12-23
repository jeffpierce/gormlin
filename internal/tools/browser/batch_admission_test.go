package browser

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestBatchPlanChecksEveryStepBeforeRunning(t *testing.T) {
	rig := newBatchRig(t, newBatchPage("#a"))
	execution := tools.ExecutionContextFrom(rig.ctx)
	execution.PermissionTier.Tier = seam.PermissionTierPlan
	ctx := tools.WithExecutionContext(rig.ctx, execution)
	mixed, _ := rig.run(t, ctx, readText+","+clickA)
	if !mixed.IsError || !strings.Contains(mixed.Content, "actions[1] (click_selector)") {
		t.Errorf("mixed: %s", mixed.Content)
	}
	rig.wantDid(t)
	reads, _ := rig.run(t, ctx, readText)
	if reads.IsError {
		t.Fatal(reads.Content)
	}
	rig.wantDid(t, "read")
}

func TestBatchSelectorOnlyAfterAdmission(t *testing.T) {
	for _, reason := range []string{"takeover", "ownership", "replacement", "during_wait"} {
		t.Run(reason, func(t *testing.T) {
			page := newBatchPage("#a")
			rig := newBatchRig(t, page)
			if reason == "during_wait" {
				delete(page.present, "#a")
			}
			rig.family.TakeOperatorMark = func(context.Context, string, bool) (string, bool) {
				return "reload", reason == "takeover" || reason == "during_wait" && page.polls > 0
			}
			rig.family.AdmitMutation = func(ctx context.Context, _ string) (context.Context, error) {
				if reason == "ownership" {
					return nil, errors.New("not yours")
				}
				if reason == "replacement" {
					page.document = pageDocument("2")
				}
				return ctx, nil
			}
			result, _ := rig.run(t, rig.ctx, clickA)
			want := 0
			if reason == "during_wait" {
				want = 1
			}
			if !result.IsError || page.polls != want {
				t.Fatalf("polls=%d result=%s", page.polls, result.Content)
			}
			rig.wantDid(t)
		})
	}
}
