package dag

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type onePool struct{ pool routing.Pool }

func (o onePool) Get(_ context.Context, id string) (routing.Pool, bool, error) {
	return o.pool, id == o.pool.ID, nil
}

// Decide stands in for the local decision model: a synthetic prompt that asks
// to think is level 3, anything else level 0.
func (o onePool) Decide(_ context.Context, state routing.DecisionState) (routing.Verdict, error) {
	p := [routing.Levels]float64{0.7, 0.2, 0.05, 0.05}
	if strings.Contains(state.Text, "think") {
		p = [routing.Levels]float64{0.01, 0.04, 0.15, 0.8}
	}
	effort := "low"
	if strings.Contains(state.Text, "think") {
		effort = "high"
	}
	return routing.Verdict{Level: routing.ScoreLevel(p), Gate: routing.GateScore, WorkP: 1, P: p, Effort: effort}, nil
}

func poolIntent(account, model string) seam.RouteModelIntent {
	return seam.RouteModelIntent{AccountID: seam.OpaqueID(account), RouteInstanceID: seam.OpaqueID("route-" + account),
		RouteTypeID: "RT-X", CredentialReference: seam.CredentialReferenceID("cred-" + account), BillingLaneID: "payer",
		VendorModelID: model, ExecutionMode: seam.ExecutionModeOrdinary}
}

func poolSnapshot(accounts ...string) config.Snapshot {
	state := &config.ProviderState{RouteGenerations: map[string]int{}}
	for _, a := range accounts {
		state.Desired.Routes = append(state.Desired.Routes, providerconfig.Route{ID: "route-" + a, AccountID: a, TypeID: "RT-X", CredentialID: "cred-" + a, Enabled: true})
		state.RouteGenerations["route-"+a] = 3
	}
	return config.Snapshot{Revision: 7, Config: config.Config{Providers: state}}
}

// taskStore builds a Store whose member validation accepts only the live accounts.
func taskStore(onFailure routing.FailureMode, live ...string) (*Store, *runDoc, *taskDoc, *strings.Builder) {
	logs := &strings.Builder{}
	pool := routing.Pool{ID: "pool-1", Name: "swarm", OnFailure: onFailure, Members: []routing.Member{
		{Route: poolIntent("a", "m-quick"), Level: routing.LevelPtr(0), Effort: routing.EffortAuto},
		{Route: poolIntent("b", "m-deep"), Level: routing.LevelPtr(3), Effort: "high"}}}
	s := &Store{pools: onePool{pool}, log: slog.New(slog.NewTextHandler(io.MultiWriter(logs), &slog.HandlerOptions{Level: slog.LevelDebug})),
		checkMember: func(_ context.Context, snap config.Snapshot, c seam.RouteModelCoordinate) (seam.RouteModelCoordinate, error) {
			for _, a := range live {
				if string(c.AccountID) == a {
					c.RouteGeneration, c.ConfigurationRevision = snap.Config.Providers.RouteGenerations[string(c.RouteInstanceID)], snap.Revision
					return c, nil
				}
			}
			return c, invalid("route_disabled", "route disabled")
		}}
	task := &taskDoc{ID: "t1", Spec: seam.DAGTaskSpec{Instructions: "do the small thing"},
		Binding: dagSelection{RouteModel: &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{PoolID: "pool-1"},
			ObservationProvenance: seam.RouteModelObservationUnavailable}}}
	return s, &runDoc{RunID: "r1"}, task, logs
}

func TestPoolTaskReachesChildAdmissionAsChosenMember(t *testing.T) {
	s, run, task, logs := taskStore("", "a", "b")
	choice, err := s.resolveTaskPool(context.Background(), run, task, poolSnapshot("a", "b"), 0)
	member, effort, notes := choice.Member, choice.Effort, choice.Notes
	if err != nil || len(notes) != 0 {
		t.Fatalf("resolve: %v %v", err, notes)
	}
	// A level-0 prompt gets the level-0 member: its concrete account, route, model and generation go to child admission.
	if member.AccountID != "a" || member.RouteInstanceID != "route-a" || member.VendorModelID != "m-quick" || member.RouteGeneration != 3 || member.ConfigurationRevision != 7 {
		t.Fatalf("child admission would not get member a: %+v", member)
	}
	plan := taskAdmissionPlan{PoolEffort: effort}
	if plan.taskEffort("") != "low" || plan.taskEffort("max") != "max" {
		t.Fatalf("effort: pool %q, task-owned must win", plan.taskEffort(""))
	}
	if !strings.Contains(logs.String(), "routing.choice") || !strings.Contains(logs.String(), "decision_point=dag_task") || !strings.Contains(logs.String(), "level=0") {
		t.Fatalf("missing dag_task receipt:\n%s", logs)
	}
	task.Spec.Instructions = "think hard about this"
	choice, _ = s.resolveTaskPool(context.Background(), run, task, poolSnapshot("a", "b"), 0)
	member, effort = choice.Member, choice.Effort
	if member.AccountID != "b" || member.VendorModelID != "m-deep" || effort != "high" {
		t.Fatalf("deep task: %+v effort=%q", member, effort)
	}
}

func TestPoolTaskFailsByDefaultNamingTheMember(t *testing.T) {
	s, run, task, logs := taskStore("", "b")
	_, err := s.resolveTaskPool(context.Background(), run, task, poolSnapshot("a", "b"), 0)
	typed, ok := err.(seam.TypedError)
	if !ok || typed.Code != seam.CodeDAGHeld || typed.UnderlyingCause.Type != "task_pool_member_unavailable" ||
		!strings.Contains(typed.Message, "member 1") || !strings.Contains(typed.Message, "m-quick") {
		t.Fatalf("want a typed hold naming member 1, got %#v", err)
	}
	if strings.Contains(logs.String(), "fallback activated") {
		t.Fatal("default must not fall back")
	}
}

func TestPoolTaskOptInFallbackReportsIt(t *testing.T) {
	s, run, task, logs := taskStore(routing.OnFailureNext, "b")
	choice, err := s.resolveTaskPool(context.Background(), run, task, poolSnapshot("a", "b"), 0)
	member, notes := choice.Member, choice.Notes
	if err != nil || member.AccountID != "b" || len(notes) != 1 || !strings.Contains(notes[0], "member 1") || !strings.Contains(notes[0], "using member 2") {
		t.Fatalf("fallback: %+v notes=%v err=%v", member, notes, err)
	}
	if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "fallback activated") {
		t.Fatalf("missing WARN receipt:\n%s", logs)
	}
}

func TestPoolReferenceIsAValidTaskChoice(t *testing.T) {
	ref := &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{PoolID: "pool-1"}, ObservationProvenance: seam.RouteModelObservationUnavailable}
	if !validDAGRouteChoice(ref) {
		t.Fatal("DAG validation must accept a pool reference")
	}
}
