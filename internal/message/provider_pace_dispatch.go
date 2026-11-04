package message

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// waitForProviderPace holds one provider request until its exact account/route
// may start. Ordinary spacing is INFO; an observed provider cooldown is a
// degradation of this operation, so it is WARN with the provider evidence and
// the exact resume time, and the active-work projection shows it to the user.
func (a *Authority) waitForProviderPace(ctx context.Context, operationID seam.OpaqueID, key providerRouteKey) error {
	since := time.Now()
	var reported time.Time
	cooled := false
	queueWait, queueDepth, err := a.requestPacer.waitWithDepth(ctx, key, func(wait providerPaceWait, first bool) {
		a.requestPacer.recordWait(operationID, key, since, wait)
		if !wait.cooldown {
			if first {
				a.log.Info("message: provider route queued", "module", "message", "operation_id", operationID,
					"account_id", key.accountID, "route_instance_id", key.routeID,
					"queue_depth", wait.depth, "remaining_ms", wait.remaining.Milliseconds(), "reason", seam.ProviderWaitPace)
			}
			return
		}
		cooled = true
		if wait.until.Equal(reported) {
			return
		}
		reported = wait.until
		a.log.Info("message: provider route cooldown wait", "receipt", true, "module", "message", "operation_id", operationID,
			"account_id", key.accountID, "route_instance_id", key.routeID, "reason", seam.ProviderWaitCooldown,
			"provider_status", wait.status, "provider_cause", wait.cause, "delay_source", wait.source,
			"retry_after_ms", durationMS(wait.retryAfter), "remaining_ms", wait.remaining.Milliseconds(),
			"resume_at", wait.until.UTC().Format(time.RFC3339Nano), "queue_depth", wait.depth, "extended", !first,
			"decision_point", "provider_pace")
	})
	a.requestPacer.clearWait(operationID)
	if queueWait < time.Millisecond && err == nil {
		return nil
	}
	outcome := "ready"
	if err != nil {
		outcome = "failed"
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			outcome = "cancelled"
		}
	}
	fields := []any{"module", "message", "operation_id", operationID,
		"account_id", key.accountID, "route_instance_id", key.routeID,
		"queue_ms", queueWait.Milliseconds(), "queue_depth", queueDepth,
		"outcome", outcome, "cause", err, "provider_cooldown", cooled}
	if cooled {
		a.log.Log(context.Background(), warnWhen(outcome == "failed"), "message: provider route cooldown wait ended", append(fields, "effect", "the request waited out the account route cooldown")...)
	} else {
		a.log.Info("message: provider route pace", fields...)
	}
	return err
}
