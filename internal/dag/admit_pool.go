package dag

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// autoTaskRefusal: Auto is built per chat message from the chat's account route; a DAG task names a model or a saved pool.
const autoTaskRefusal = "Auto without a named pool routes chat messages only. Name a model or a route pool for this task."

// PoolSource resolves a pool reference named by a DAG task, and asks the
// local decision model (routing.Pools) which level the task's prompt needs.
type PoolReader interface {
	Get(ctx context.Context, id string) (routing.Pool, bool, error)
}

type PoolSource interface {
	PoolReader
	Decide(ctx context.Context, state routing.DecisionState) (routing.Verdict, error)
}

// taskEffort is the task's own effort, else the chosen pool member's.
func (p taskAdmissionPlan) taskEffort(own string) string {
	if own != "" {
		return own
	}
	return p.PoolEffort
}

// validateTaskRoute checks a task's route choice at DAG creation. A pool is
// only checked for existence here; its member is picked, and the member's
// route validated, when the task is admitted.
func (s *Store) validateTaskRoute(ctx context.Context, revision uint64, choice seam.RouteModelCoordinate) error {
	if !choice.IsPool() {
		return s.configuration.ValidateWorkRouteModel(ctx, revision, choice)
	}
	if choice.IsAutoPool() {
		return invalid("task_pool_auto_chat_only", autoTaskRefusal)
	}
	if s.pools == nil {
		return invalid("task_pool_unavailable", "Route pools are unavailable, so a task cannot name a pool.")
	}
	if _, found, err := s.pools.Get(ctx, choice.PoolID); err != nil {
		if admissionNeedsReconciliation(err) {
			return err
		}
		return invalid("task_pool_unreadable", "The route pool could not be read.")
	} else if !found {
		return invalid("task_pool_missing", "The task names a route pool that does not exist.")
	}
	return nil
}

// resolveTaskPool picks the member for one task attempt: the decision model
// that decides chat messages reads the task's own prompt (bounded the same
// way) and picks the level. A decision failure holds the task naming the
// cause; there is no fallback rule. Each member is checked against the
// saved provider configuration; a member that cannot run fails the task
// admission by default (held, naming the member), or, with the pool's opt-in,
// the next member is tried and each use is returned as a note for the run log.
func (s *Store) resolveTaskPool(ctx context.Context, run *runDoc, task *taskDoc, snapshot config.Snapshot, minLevel int) (poolChoice, error) {
	log := s.admissionLogger(ctx).With("module", string(seam.ModuleRouting), "run_id", run.RunID, "task_id", task.ID)
	ref := task.Binding.RouteModel
	fail := func(cause, message string) (poolChoice, error) {
		log.Warn("routing: pool unusable", "receipt", true, "decision_point", "dag_task", "pool_id", ref.PoolID, "cause", cause, "effect", "task held")
		return poolChoice{}, held(cause, message)
	}
	if ref.IsAutoPool() {
		return fail("task_pool_auto_chat_only", autoTaskRefusal)
	}
	if s.pools == nil {
		return fail("task_pool_unavailable", "Route pools are unavailable, so this task's pool cannot be resolved.")
	}
	source := s.pools
	if binder, ok := source.(interface {
		Bind(context.Context) (*routing.Pools, error)
	}); ok {
		bound, err := binder.Bind(ctx)
		if err != nil {
			if admissionNeedsReconciliation(err) {
				return poolChoice{}, err
			}
			if refusal, ok := err.(*routing.RefError); ok {
				return fail(refusal.Cause, refusal.Message)
			}
			return fail("route_pool_unreadable", "Route configuration could not be read.")
		}
		source = bound
	}
	pool, found, err := source.Get(ctx, ref.PoolID)
	if err != nil {
		if admissionNeedsReconciliation(err) {
			return poolChoice{}, err
		}
		return fail("task_pool_unreadable", "The route pool could not be read.")
	}
	if !found {
		return fail("task_pool_missing", "The task's route pool no longer exists. Edit the task to name a model or another pool.")
	}
	state := routing.StateFromText(task.Spec.Instructions)
	verdict := routing.Verdict{}
	var decision routing.Decision
	if task.Pending != nil {
		// A reviewer rejected the last attempt, or a ruling ordered a retry: no
		// decision model. The ruled member answers, else the pool's cheapest
		// member at or above the ordered level.
		var ok bool
		if decision, ok = pendingPick(pool, task.Pending, minLevel); !ok {
			return fail(causeNoHigherMember, fmt.Sprintf("The task's route pool has no member at level %d or above for the reviewer-ordered retry.", minLevel))
		}
		verdict.Level = decision.Level
	} else {
		var err error
		if verdict, err = source.Decide(ctx, state); err != nil {
			if admissionNeedsReconciliation(err) {
				return poolChoice{}, err
			}
			var failed *routing.DecideError
			if errors.As(err, &failed) {
				return fail(failed.Cause, failed.Message)
			}
			return fail(routing.DeciderRequestFailed, "The decision model could not decide this task's level.")
		}
		if decision, err = routing.Pick(pool, verdict.Level, verdict.Effort, 0, nil); err != nil {
			return fail("task_pool_empty", "The task's route pool has no members.")
		}
	}
	routing.LogChoice(ctx, log, "dag_task", pool, decision, verdict, state, fmt.Sprint(snapshot.Revision))
	var notes []string
	for n, idx := range decision.Order {
		member := pool.Members[idx]
		coordinate := seam.RouteModelCoordinate{RouteModelIntent: member.Route, ObservationProvenance: seam.RouteModelObservationUnavailable}
		current, err := s.checkPoolMember(ctx, snapshot, coordinate)
		if err == nil {
			effort := routing.EffortAsResolved(member, decision.JudgedEffort).Value
			return poolChoice{Member: current, Effort: effort, Notes: notes, Level: decision.Level, Account: string(member.Route.AccountID), Model: member.Route.VendorModelID}, nil
		}
		if admissionNeedsReconciliation(err) {
			return poolChoice{}, err
		}
		reason := poolCause(err)
		label := fmt.Sprintf("member %d (model %s, account %s)", idx+1, member.Route.VendorModelID, member.Route.AccountID)
		log.Warn("routing: member cannot run", "receipt", true, "decision_point", "dag_task", "pool", pool.Name,
			"member_index", idx, "vendor_model_id", member.Route.VendorModelID, "account_id", member.Route.AccountID,
			"reason", reason, "fallback_enabled", pool.FallbackEnabled())
		if !pool.FallbackEnabled() || n == len(decision.Order)-1 {
			return poolChoice{}, held("task_pool_member_unavailable",
				fmt.Sprintf("Pool %q %s cannot run: %s.", pool.Name, label, reason))
		}
		next := decision.Order[n+1]
		note := fmt.Sprintf("Pool %q: %s could not run (%s); using member %d (model %s) instead.", pool.Name, label, reason, next+1, pool.Members[next].Route.VendorModelID)
		notes = append(notes, truncateNote(note))
		log.Warn("routing: fallback activated", "receipt", true, "decision_point", "dag_task", "pool", pool.Name,
			"from_member", idx, "to_member", next, "to_vendor_model_id", pool.Members[next].Route.VendorModelID,
			"to_account_id", pool.Members[next].Route.AccountID, "reason", reason, "at", time.Now().UTC().Format(time.RFC3339))
	}
	return poolChoice{}, held("task_pool_member_unavailable", "No member of the pool can run.")
}

// checkPoolMember refreshes the member against the current provider
// configuration and validates it the way any task route is validated.
func (s *Store) checkPoolMember(ctx context.Context, snapshot config.Snapshot, member seam.RouteModelCoordinate) (seam.RouteModelCoordinate, error) {
	if s.checkMember != nil {
		return s.checkMember(ctx, snapshot, member)
	}
	current, err := currentDAGRouteChoice(member, snapshot)
	if err == nil {
		err = s.configuration.ValidateWorkRouteModel(ctx, snapshot.Revision, current)
	}
	return current, err
}

// poolCause is the host-owned cause type of a member's failure, never free text.
func poolCause(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Type != "" {
		return typed.UnderlyingCause.Type
	}
	return diagnosticCause(err)
}

func truncateNote(note string) string {
	for len(note) > 400 {
		_, size := utf8.DecodeLastRuneInString(note)
		note = note[:len(note)-size]
	}
	return note
}
