package browser

import (
	"context"
	"errors"
	"testing"
)

func TestBatchSelectorOnlyAfterAdmission(t *testing.T) {
	for _, reason := range []string{"takeover", "ownership", "replacement"} {
		t.Run(reason, func(t *testing.T) {
			page := newBatchPage("#a")
			rig := newBatchRig(t, page)
			rig.family.TakeOperatorMark = func(context.Context, string, bool) (string, bool) {
				return "reload", reason == "takeover"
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
			if !result.IsError || page.polls != 0 {
				t.Fatalf("polls=%d result=%s", page.polls, result.Content)
			}
			rig.wantDid(t)
		})
	}
}
