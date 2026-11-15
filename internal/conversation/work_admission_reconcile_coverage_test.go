package conversation

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestWorkAdmissionReconcileCoverageWaitCancelsAndRetries(t *testing.T) {
	s, dispatch, cmd, accepted, ctx, _ := pendingWorkResumeFixture(t)
	releaseCoverage := lockAcceptedWork(cmd.ConversationID)
	waitCtx, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel()
	err := s.reconcileDispatchAdmission(waitCtx, cmd, accepted, &dispatch.command)
	releaseCoverage()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("coverage wait did not honor cancellation: %v", err)
	}
	if err = s.reconcileDispatchAdmission(ctx, cmd, accepted, &dispatch.command); err != nil {
		t.Fatalf("exact retry after coverage release: %v", err)
	}
}

func TestWorkAdmissionReconcileRefusesChangedStandingOwner(t *testing.T) {
	s, dispatch, cmd, accepted, ctx, _ := pendingWorkResumeFixture(t)
	if err := s.transcriptFiles.AppendFact(context.Background(), string(cmd.ConversationID), factRoot, ConversationRoot{StandingAgentID: "changed-owner", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if err := s.reconcileDispatchAdmission(ctx, cmd, accepted, &dispatch.command); err == nil {
		t.Fatal("changed standing owner was silently accepted")
	} else {
		var typed seam.TypedError
		if !errors.As(err, &typed) || typed.Code != seam.CodeGenerationStale {
			t.Fatalf("changed owner did not retain its stale identity cause: %v", err)
		}
	}
	_, replay, err := dispatch.Prepare(context.Background())
	var pending *seam.WorkAdmissionUnsettledError
	if replay != nil || !errors.As(err, &pending) || pending.OperationID != accepted.OperationID {
		t.Fatalf("changed owner lost original pending operation: %+v %v", replay, err)
	}
}
