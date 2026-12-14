package conversation

import (
	"context"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestWorkOriginIsKeyedByItsIdNotItsProducer(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	origin := seam.NewOpaqueID()
	target := seam.ConversationCoordinate{ConversationID: "child", StandingAgentID: "worker", HeadID: "head", Generation: 1}
	owner := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: "owner", ConversationID: "parent", StandingAgentID: "agent"}
	other := owner
	other.ResourceID = "other"
	enrollment := seam.WorkExecutionEnrollment{Producer: owner, OriginKind: "child", Target: target, Command: seam.WorkExecutionEnroll{WorkOriginID: origin, ProducerRevision: 1, ExpectedConfigRevision: 1}}
	decision := seam.WorkAdmissionDecision{WorkOriginID: origin, Command: seam.WorkDispatchCommand{CommandID: "command", WorkOriginID: origin}}
	work.mu.Lock()
	work.origins[origin] = workOriginEntry{producer: owner, revision: 1, origin: dispatchOrigin{kind: "child", target: target}}
	work.enrollments[origin] = workEnrollEntry{enrollment: enrollment}
	work.decisions[workDecisionKey{origin, "command"}] = decision
	work.mu.Unlock()
	t.Cleanup(func() {
		work.mu.Lock()
		delete(work.origins, origin)
		delete(work.enrollments, origin)
		delete(work.decisions, workDecisionKey{origin, "command"})
		work.mu.Unlock()
	})
	if got, err := s.readExecutionEnrollment(origin); err != nil || !reflect.DeepEqual(got, enrollment) {
		t.Fatalf("original producer could not read enrollment: %+v, %v", got, err)
	}
	var callbacks atomic.Int32
	producer, err := s.NewWorkProducer(ctx, other, func(context.Context, seam.WorkProducerIdentity, int64) error {
		callbacks.Add(1)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	command := seam.WorkDispatchCommand{CommandID: "command", WorkOriginID: origin, ProducerRevision: 1, ExpectedConfigRevision: 1, Target: target}
	dispatch, err := s.NewWorkDispatch(producer, seam.SurfaceEndpoint{}, command)
	if err != nil {
		t.Fatal(err)
	}
	checks := map[string]func() error{
		"dispatch replay":     func() error { _, _, e := dispatch.Prepare(ctx); return e },
		"decision read":       func() error { _, e := s.ReadWorkAdmissionDecision(ctx, producer, origin, "command"); return e },
		"invocation read":     func() error { _, e := s.ReadWorkInvocation(ctx, producer, origin); return e },
		"execution read":      func() error { _, e := s.ReadWorkExecution(ctx, producer, origin); return e },
		"existing enrollment": func() error { _, e := s.EnrollWorkExecution(ctx, producer, enrollment.Command); return e },
		"execution plan": func() error {
			_, e := s.PrepareWorkExecutionPlan(ctx, producer, seam.WorkExecutionPlanRequest{WorkOriginID: origin, ProducerRevision: 1, ExpectedConfigRevision: 1, Target: target})
			return e
		},
		"wake read": func() error { _, e := s.ReadInboxWake(ctx, producer, origin); return e },
	}
	// The origin id is the key: a call from another producer is answered from the
	// saved origin, never refused for who registered it.
	for name, check := range checks {
		var typed seam.TypedError
		if err := check(); errors.As(err, &typed) && typed.UnderlyingCause.Type == "work_origin_producer_mismatch" {
			t.Errorf("%s: refused for its producer: %v", name, err)
		}
	}
	if got, err := s.EnrollWorkExecution(ctx, producer, enrollment.Command); err != nil || !reflect.DeepEqual(got, enrollment) {
		t.Fatalf("another producer did not get the saved enrollment: %+v %v", got, err)
	}
	work.mu.Lock()
	gotEnrollment, gotDecision := work.enrollments[origin].enrollment, work.decisions[workDecisionKey{origin, "command"}]
	work.mu.Unlock()
	if !reflect.DeepEqual(gotEnrollment, enrollment) || !reflect.DeepEqual(gotDecision, decision) {
		t.Fatalf("a read by another producer changed retained work: enrollment=%+v decision=%+v", gotEnrollment, gotDecision)
	}
}
