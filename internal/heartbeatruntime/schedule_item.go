package heartbeatruntime

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// scheduleMissing is the store's typed not-found for a schedule id.
func scheduleMissing(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.Code == seam.CodeConfigItemMissing
}

// logScheduleItem is the per-item receipt line shared with MCP servers and
// route pools (gormlin:189). Revisions are the schedule's own revision.
func (s *Service) logScheduleItem(op seam.ConfigItemOp, commandID, scheduleID seam.OpaqueID, before, after int64, outcome string, err error) {
	fields := []any{"module", "config", "receipt", true, "command_id", commandID, "source", "heartbeat",
		"kind", string(seam.ConfigItemSchedule), "op", string(op), "item_id", scheduleID,
		"revision_before", before, "revision_after", after, "outcome", outcome}
	if err != nil {
		code := "untyped"
		var typed seam.TypedError
		if errors.As(err, &typed) {
			code = string(typed.Code)
		}
		fields = append(fields, "error_code", code, "cause", err.Error())
	}
	s.Logger.Info("configuration item patched", fields...)
}

func itemOutcome(err error) string {
	switch {
	case err == nil:
		return "applied"
	case scheduleMissing(err):
		return "not_found"
	}
	return "rejected"
}
