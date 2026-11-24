package conversation

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A person's own delete of a child job is not held by a result the parent never received (it is logged). A delete the
// storage sweep makes on its own is: a timer must never remove the only copy of an undelivered result.
func TestAnUnattendedChildJobDeleteIsHeldByAnUndeliveredResult(t *testing.T) {
	ctx := context.Background()
	p := newRestartProfile(t, ctx)
	p.restart(t, false)
	c := p.admitChild(t, ctx, p.producerIdentity(seam.DAGRunWorkProducerKind, "run-unattended"), "worker", true)
	p.capture(t, ctx, &c)
	job, _, err := p.h.Jobs.ReadRetained(string(c.admission.WorkOriginID))
	if err != nil {
		t.Fatal(err)
	}
	err = p.s.VerifyChildJobDeletion(jobfiles.WithUnattendedDelete(ctx), job)
	if err == nil || !strings.Contains(err.Error(), "still owed to its parent") || !strings.Contains(err.Error(), string(c.resultID)) {
		t.Fatalf("an unattended delete of a child with an undelivered result = %v, want a refusal naming the result", err)
	}
	if err = p.s.VerifyChildJobDeletion(ctx, job); err != nil {
		t.Fatalf("a person's own delete was held: %v", err)
	}
}
