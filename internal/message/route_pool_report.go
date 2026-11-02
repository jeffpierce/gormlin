package message

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	noticePoolChoice   = "route_pool_choice"
	noticePoolFallback = "route_pool_fallback"
)

func memberLabel(pool routing.Pool, i int) string {
	m := pool.Members[i].Route
	return fmt.Sprintf("member %d (model %s, account %s)", i+1, m.VendorModelID, m.AccountID)
}

// poolRefusal is a pool-level refusal raised before any member is tried.
func poolRefusal(cause, message string) seam.TypedError {
	return seam.TypedError{Code: seam.CodeConfigInvalid, Phase: seam.PhaseValidation,
		Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual,
		Presentation: seam.PresentationUserAction, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "message.route_pool", Type: cause}}
}

// memberFailure is the default outcome when the chosen member cannot run: the
// turn fails here, naming the pool, the member and the reason. The original
// error's code, phase and cause type are kept.
func memberFailure(pool routing.Pool, i int, base *seam.TypedError, reason string) seam.TypedError {
	typed := poolRefusal(reason, "")
	if base != nil {
		typed = *base
	}
	typed.Message = fmt.Sprintf("Pool %q %s cannot run: %s.", pool.Name, memberLabel(pool, i), reason)
	if !pool.FallbackEnabled() {
		typed.Message += ` Pick another model, or turn on "on failure, try the next member" for this pool.`
	} else {
		typed.Message += " No later member could run either."
	}
	typed.UnderlyingCause.Source = "message.route_pool"
	if typed.UnderlyingCause.Type == "" {
		typed.UnderlyingCause.Type = reason
	}
	return typed
}

// logPoolChoice is the routing.choice receipt: lengths and flags, never text.
func logPoolChoice(log *slog.Logger, pool routing.Pool, d routing.Decision, sig routing.Signals, revision seam.ConfigRevision) {
	m := pool.Members[d.Chosen].Route
	log.Info("routing.choice", "receipt", true, "decision_point", "route_choice", "pool_id", pool.ID, "pool", pool.Name,
		"member_index", d.Chosen, "members", len(pool.Members), "account_id", m.AccountID,
		"route_instance_id", m.RouteInstanceID, "vendor_model_id", m.VendorModelID,
		"rule", d.Rule, "tier", d.Tier, "effort", d.Effort, "effort_source", d.EffortSource,
		"message_chars", sig.MessageChars, "image_count", sig.ImageCount, "document_count", sig.DocumentCount,
		"continuation", sig.Continuation, "hint", sig.Hint, "fallback_enabled", pool.FallbackEnabled(),
		"config_revision", revision)
}

// announcePool records the turn's route label and one line per fallback
// activation as operation-anchored conversation notices, so the operator sees
// them in the transcript. Never silent: a notice that could not be recorded is
// reported by recordContextNotice's own WARN.
func (a *Authority) announcePool(ctx context.Context, job *dispatchJob, pick *poolPick, log *slog.Logger) {
	if pick == nil || job.routeModel == nil {
		return
	}
	effort := "provider default effort"
	if job.op.requestSettings != nil && job.op.requestSettings.Effort != "" {
		effort = job.op.requestSettings.Effort
	}
	op := string(job.op.operationID)
	label := fmt.Sprintf("%s -> %s, %s", pick.pool.Name, job.routeModel.VendorModelID, effort)
	log.Info("routing: route label", "receipt", true, "decision_point", "route_choice", "label", label,
		"pool", pick.pool.Name, "member_index", pick.member, "rule", pick.decision.Rule)
	a.recordContextNotice(ctx, job, noticePoolChoice, label, op+":"+noticePoolChoice)
	for i, step := range pick.steps {
		text := fmt.Sprintf("Pool %q: %s could not run (%s); using %s instead.", pick.pool.Name,
			memberLabel(pick.pool, step.from), step.reason, memberLabel(pick.pool, step.to))
		a.recordContextNotice(ctx, job, noticePoolFallback, text, fmt.Sprintf("%s:%s:%d", op, noticePoolFallback, i))
	}
}
