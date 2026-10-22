package goalruntime

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type selfStoppingCanceler struct {
	cancelSource context.CancelFunc
	called       bool
}

func (c *selfStoppingCanceler) Cancel(ctx context.Context, operation seam.OpaqueID) (seam.CancelOutcome, error) {
	if ctx.Err() != nil || operation == "" {
		return "", context.Canceled
	}
	if operation == "primary-active" {
		c.called = true
		c.cancelSource()
	}
	return seam.CancelEffectUncertain, nil
}

func TestStopEffectsOutliveSelfCancellationButFollowHostLifetime(t *testing.T) {
	ctx := context.Background()
	db, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "goal-stop-effects.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	applyGoalSchema(t, ctx, db)
	seedStopGoal(t, ctx, db)

	hostLifetime, cancelHost := context.WithCancel(context.Background())
	source, cancelSource := context.WithCancel(context.WithValue(context.Background(), stopContextKey{}, "accepted-stop"))
	canceler := &selfStoppingCanceler{cancelSource: cancelSource}
	runtime := New(goals.NewStore(db, nil, nil), canceler)
	runtime.SetStopEffectsContextFactory(func(source context.Context) (context.Context, func()) {
		effects, cancel := context.WithCancel(context.WithoutCancel(source))
		stopHost := context.AfterFunc(hostLifetime, cancel)
		return effects, func() { stopHost(); cancel() }
	})
	runtime.SetGoalOperationStateReader(stopOperationStates{
		"primary-active":    {Known: true, State: "accepted"},
		"primary-finished":  {Known: true, Terminal: true, State: "completed"},
		"primary-uncertain": {Known: true, State: "uncertain"},
	})
	childStopped := false
	runtime.SetChildStopper(func(effectCtx context.Context, _ seam.OpaqueID, children []seam.GoalChildOriginReference) error {
		if effectCtx.Err() != nil || effectCtx.Value(stopContextKey{}) != "accepted-stop" {
			return context.Canceled
		}
		childStopped = len(children) == 1 && children[0].WorkOriginID == "child-origin"
		outcome, err := canceler.Cancel(effectCtx, "delegated-child")
		if err != nil {
			return err
		}
		return runtime.RecordGoalCancellation(effectCtx, seam.GoalCancellationObservation{
			GoalID: "goal", OperationID: "delegated-child", State: string(outcome), ObservedAt: time.Now().UTC(),
		})
	})

	receipt, err := runtime.ApplyGoal(source, seam.GoalCommand{
		SchemaVersion: seam.SchemaGoalsApply, CommandID: "self-stop-effects", Action: seam.GoalStop,
		GoalID: "goal", GoalRevision: 1,
	}, seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "principal", DirectHumanRequest: true})
	if err != nil {
		t.Fatal(err)
	}
	if !canceler.called || !childStopped || source.Err() == nil {
		t.Fatalf("self-stop effects: cancel=%v child=%v source=%v", canceler.called, childStopped, source.Err())
	}
	if receipt.ReceiptID == "" {
		t.Fatal("stop receipt was not retained")
	}
	view, err := runtime.ReadGoal(context.Background(), seam.GoalReadQuery{GoalID: "goal", PrincipalID: "principal", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Goals) != 1 {
		t.Fatalf("cancellation observation missing: %+v", view.Goals)
	}
	observed := make(map[seam.OpaqueID]string)
	for _, observation := range view.Goals[0].Cancellations {
		observed[observation.OperationID] = observation.State
	}
	if observed["primary-active"] != string(seam.CancelEffectUncertain) || observed["delegated-child"] != string(seam.CancelEffectUncertain) {
		t.Fatalf("cancellation observations = %+v", observed)
	}

	cancelHost()
}

type stopContextKey struct{}
