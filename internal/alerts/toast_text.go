package alerts

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// toastText is the title and body of the OS toast for any event kind: every
// kind can be switched on, so every kind has words. Holds, blocked goals and
// schedule runs use the same mapping as the in-app notice (noticeText); a run opens in Jobs
// when the toast is clicked, so its body names the run.
func (d *ToastDelivery) toastText(ctx context.Context, event seam.AlertEvent) (string, string) {
	switch event.EventKind {
	case seam.AlertTaskHolding, seam.AlertGoalBlocked, seam.AlertScheduleRun:
		return noticeText(event)
	case seam.AlertAgentNotify:
		return event.Title, event.Reason
	case seam.AlertSessionBudget:
		return "Session token budget warning", event.Reason
	case seam.AlertTaskFailed:
		return "A task failed", "Open the run in Gormlin to see what failed."
	case seam.AlertDAGComplete:
		return "A job finished", "Open the run in Gormlin to review the result."
	case seam.AlertCeilingReached:
		stop, found := d.store.ceilingStop(event.ID)
		lane := ""
		if found && d.laneName != nil {
			lane = d.laneName(ctx, stop.Scope)
		}
		return ceilingNotice(stop, found, lane)
	}
	return "Gormlin alert", "Open Gormlin to see it."
}

// toastSettled: the event's toast was shown, or was decided against for good
// (it predates this start, its switch was off, or another toast already
// reported the same ceiling stop).
func toastSettled(state string) bool {
	return state == "delivered" || state == "skipped_startup" || state == "skipped_disabled" || state == toastSameCeiling
}

// toastSameCeiling is the delivery state of a ceiling event whose stop an
// earlier toast already reported: one toast per ceiling stop, not per request.
const toastSameCeiling = "skipped_same_ceiling"

// SetLaneNames supplies how a ceiling toast names its lane. Without it the
// toast says "A lane".
func (d *ToastDelivery) SetLaneNames(name func(context.Context, seam.RequestLimitScope) string) {
	if d != nil {
		d.laneName = name
	}
}
