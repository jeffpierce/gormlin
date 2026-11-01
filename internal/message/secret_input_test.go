package message

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestSecretInputStopReleasesExactOperatorWait(t *testing.T) {
	op := testWaitingOp("private-op")
	a := testOperatorAuthority(map[seam.OpaqueID]*opState{"private-op": op})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	op.cancelFunc = cancel
	entered := make(chan struct{})
	a.secretInput = func(ctx context.Context, _ string, _ seam.SecretInputQuestion) (seam.SecretInputAnswer, error) {
		close(entered)
		<-ctx.Done()
		return seam.SecretInputAnswer{}, ctx.Err()
	}
	host := &seam.HostToolControl{}
	a.attachSecretInput(ctx, op, host)
	done := make(chan error, 1)
	go func() {
		_, err := host.SecretInput(ctx, "native-private-question", seam.SecretInputQuestion{Question: "Fixture"})
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("private question did not reach the operator")
	}
	if !a.IsOperatorWaiting(op.operationID, "native-private-question") {
		t.Fatal("private question did not park its exact accepted operation")
	}
	if outcome, err := a.Cancel(context.Background(), op.operationID); err != nil || outcome != seam.CancelEffectUnobserved {
		t.Fatalf("current Stop outcome=%s err=%v", outcome, err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("private question error=%v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("current Stop did not settle private question")
	}
	if a.parkedWaitCount() != 0 || a.IsOperatorWaiting(op.operationID, "native-private-question") {
		t.Fatal("stopped private question retained the operator wait")
	}
}

func TestSecretInputHandlerPanicReleasesOperatorWait(t *testing.T) {
	op := testWaitingOp("private-op")
	a := testOperatorAuthority(map[seam.OpaqueID]*opState{"private-op": op})
	a.secretInput = func(context.Context, string, seam.SecretInputQuestion) (seam.SecretInputAnswer, error) {
		panic("fixture-private-body")
	}
	host := &seam.HostToolControl{}
	a.attachSecretInput(context.Background(), op, host)
	answer, err := host.SecretInput(context.Background(), "private-question", seam.SecretInputQuestion{})
	if err == nil || err.Error() != "secure operator input failed" || answer.Text != "" || a.parkedWaitCount() != 0 {
		t.Fatal("private handler failure leaked data or retained the operator wait")
	}
}
