package tools

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
)

type operatorGrantAuthority interface {
	EvaluateOperatorGrant(context.Context, *seam.OperatorGrantSnapshot, toolperm.Request) toolperm.Verdict
}

type exactEffectAuthority interface {
	ApproveExactly(context.Context, askuser.Identity, toolperm.ExactEffect, func(context.Context) error) error
}

func operatorGrantRefused() error {
	return seam.TypedError{Code: "ERR-OPERATOR-GRANT-REVOKED", Phase: seam.PhaseValidation,
		Message:         "The operator’s permission for this work changed or is unavailable. No action was taken.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/tools", Type: "operator_grant_unavailable"},
		Presentation:    seam.PresentationUserAction}
}

func checkOperatorGrant(ctx context.Context, e ExecutionContext) error {
	if e.OperatorGrant == nil {
		return nil
	}
	if !e.OperatorGrant.Valid() || e.CheckOperatorGrant == nil {
		return operatorGrantRefused()
	}
	return e.CheckOperatorGrant(WithExecutionContext(ctx, e), e.OperatorGrant)
}

func inheritedVerdict(ctx context.Context, e ExecutionContext, a PermissionAuthority, req toolperm.Request, v toolperm.Verdict) toolperm.Verdict {
	if e.OperatorGrant == nil || v.Outcome == toolperm.Deny {
		return v
	}
	grants, ok := a.(operatorGrantAuthority)
	if !ok {
		return toolperm.Verdict{Outcome: toolperm.Deny, Source: "operator_grant_unavailable", Reason: "The operator’s permissions could not be checked. No action was taken."}
	}
	cap := grants.EvaluateOperatorGrant(ctx, e.OperatorGrant, req)
	if cap.Outcome == toolperm.Deny || (cap.Outcome == toolperm.Ask && v.Outcome == toolperm.Allow) {
		return cap
	}
	return v
}

// CheckExecutionOperatorGrant rechecks the actual host-admitted tool request
// just before a deferred launch or a covered external effect.
func CheckExecutionOperatorGrant(ctx context.Context) error {
	e := ExecutionContextFrom(ctx)
	if e.RecheckActionPermission != nil {
		return e.RecheckActionPermission(ctx)
	}
	return checkOperatorGrant(ctx, e)
}

func (r *Registry) actionPermissionRecheck(ctx context.Context, e ExecutionContext, req toolperm.Request) func(context.Context) error {
	r.mu.RLock()
	a := r.permission
	r.mu.RUnlock()
	var baseline toolperm.Verdict
	if a != nil {
		baseline = inheritedVerdict(ctx, e, a, req, a.Evaluate(req))
	}
	return func(c context.Context) error {
		if err := checkOperatorGrant(c, e); err != nil {
			return err
		}
		if a != nil {
			live := inheritedVerdict(c, e, a, req, a.Evaluate(req))
			if live.Outcome == toolperm.Deny || (live.Outcome == toolperm.Ask && (baseline.Outcome != toolperm.Ask || baseline.RuleKey != live.RuleKey || baseline.Source != live.Source)) {
				return operatorGrantRefused()
			}
		}
		return c.Err()
	}
}

func (r *Registry) withEffectApproval(ctx context.Context, e ExecutionContext, origin Origin) context.Context {
	r.mu.RLock()
	a := r.permission
	r.mu.RUnlock()
	exact, ok := a.(exactEffectAuthority)
	if !ok {
		return ctx
	}
	return WithExactApproval(ctx, func(actionCtx context.Context, effect toolperm.ExactEffect, recheck func(context.Context) error) error {
		if e.ParkForOperator == nil || origin.ConversationID == "" || e.OperationID == "" {
			return operatorGrantRefused()
		}
		if err := checkOperatorGrant(actionCtx, e); err != nil {
			return err
		}
		resume, err := e.ParkForOperator(actionCtx, e.ToolCallID)
		if err != nil {
			return err
		}
		resumed := false
		defer func() {
			if !resumed {
				_ = resume(actionCtx)
			}
		}()
		return exact.ApproveExactly(actionCtx, askuser.Identity{ConversationID: seam.OpaqueID(origin.ConversationID), OperationID: e.OperationID, ToolCallID: e.ToolCallID}, effect, func(checkCtx context.Context) error {
			resumed = true
			if err := resume(checkCtx); err != nil {
				return err
			}
			if recheck != nil {
				if err := recheck(checkCtx); err != nil {
					return err
				}
			}
			return CheckExecutionOperatorGrant(checkCtx)
		})
	})
}
