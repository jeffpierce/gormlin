package conversation

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Wake provenance may not create a second dispatch path around the common inbox.
func TestWakeUsesInboxWithoutSeparateDispatch(t *testing.T) {
	ctx := context.Background()
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "work-current-head.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	s := NewStore(l, nil)
	route, err := s.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := s.OpenEndpoint(ctx, "work-current-head-host")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.RegisterEndpointProcess(ctx, endpoint, seam.HostProcessIdentity{MachineID: "synthetic-machine", PID: 12345, CreationToken: "synthetic-start"}); err != nil {
		t.Fatal(err)
	}
	producer, err := s.NewWorkProducer(ctx, seam.WorkProducerIdentity{Kind: "synthetic.work", ResourceID: "synthetic-resource", PrincipalID: endpoint.PrincipalID,
		StandingAgentID: route.Target.StandingAgentID, ConversationID: route.Target.ConversationID}, func(context.Context, *ledger.WriteTx, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	choice := catalogRouteChoice()
	s.SetWorkRouteModelValidators(func(context.Context, *ledger.WriteTx, uint64, seam.RouteModelCoordinate) error { return nil },
		func(_ context.Context, _ *ledger.WriteTx, _ uint64, actual seam.RouteModelCoordinate, accepted seam.Accepted) error {
			if actual != choice || accepted.SelectedRouteModel == nil || *accepted.SelectedRouteModel != choice {
				t.Error("current-head resolution changed exact route/model/payer")
			}
			return nil
		})
	wake, err := s.AdmitWake(ctx, producer, seam.WakeCreateCommand{CommandID: "wake-command", ProducerRevision: 1, Source: route.Target, Destination: route.Target,
		RouteModel: &choice, ExpectedConfigRevision: choice.ConfigurationRevision, Input: seam.TextContent("synthetic nonprivate input")})
	if err != nil {
		t.Fatal(err)
	}
	command := seam.WorkDispatchCommand{CommandID: "dispatch-command", WorkOriginID: wake.WorkOriginID, ProducerRevision: 1, Target: wake.Destination,
		ExpectedConfigRevision: choice.ConfigurationRevision, Stream: true}
	admission, err := s.NewWorkDispatch(producer, endpoint, command)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = admission.Prepare(ctx); err == nil {
		t.Fatal("wake obtained a standalone dispatch")
	}
	delivery, err := s.ReadInboxWake(ctx, producer, wake.WorkOriginID)
	if err != nil || delivery.Item.State != "pending" || delivery.Accepted != nil {
		t.Fatalf("wake not pending in common inbox: %+v err=%v", delivery, err)
	}
	if _, err = s.EnrollWorkExecution(ctx, producer, seam.WorkExecutionEnroll{WorkOriginID: wake.WorkOriginID, ProducerRevision: 1, ExpectedConfigRevision: choice.ConfigurationRevision}); err == nil {
		t.Fatal("wake obtained separate executor enrollment")
	}
	var queueRows, invocations, enrollments int
	read, err := l.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	for _, check := range []struct {
		query string
		dest  *int
	}{
		{"SELECT count(*) FROM pending_wakes", &queueRows},
		{"SELECT count(*) FROM work_invocations WHERE work_origin_id=?", &invocations},
		{"SELECT count(*) FROM work_execution_enrollments WHERE work_origin_id=?", &enrollments},
	} {
		var args []any
		if check.dest != &queueRows {
			args = []any{wake.WorkOriginID}
		}
		if err = read.QueryRow(ctx, check.query, args...).Scan(check.dest); err != nil {
			t.Fatal(err)
		}
	}
	if queueRows != 0 || invocations != 0 || enrollments != 0 {
		t.Fatalf("duplicate dispatch state remains: queues=%d invocations=%d enrollments=%d", queueRows, invocations, enrollments)
	}
	t.Logf("one inbox item=%s state=%s legacy_queue_rows=%d wake_invocations=%d wake_enrollments=%d provider_calls=0", wake.WorkOriginID, delivery.Item.State, queueRows, invocations, enrollments)
}
