package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGoalStopAfterRestart(t *testing.T) {
	ctx := context.Background()
	p := newRestartProfile(t, ctx)
	run := p.producerIdentity(seam.DAGRunWorkProducerKind, "run")
	dag := p.admitChild(t, ctx, run, "dag worker", false)
	direct := p.admitChild(t, ctx, p.producerIdentity(MessageWorkProducerKind, "parent"), "direct", false)
	p.restart(t, true)
	if _, err := p.s.SettleChildrenAtStart(ctx); err != nil {
		t.Fatal(err)
	}
	for _, child := range []restartChild{dag, direct} {
		reply, err := p.s.StopGoalChild(ctx, ctx, "parent", child.admission.WorkOriginID, seam.NewOpaqueID())
		if err != nil || reply.Disposition != "interrupted" {
			t.Errorf("%s: %s, %v", child.admission.Producer.Kind, reply.Disposition, err)
		}
	}
	if _, err := p.s.StopGoalChild(ctx, ctx, "wrong", direct.admission.WorkOriginID, seam.NewOpaqueID()); err == nil {
		t.Fatal("accepted wrong parent")
	}
}
