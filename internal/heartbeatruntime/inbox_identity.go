package heartbeatruntime

import "github.com/jeffpierce/gormlin/internal/seam"

func heartbeatInboxSourceRef(occurrence seam.HeartbeatOccurrence) string {
	return "heartbeat schedule " + string(occurrence.ScheduleID) + " occurrence " + string(occurrence.OccurrenceID)
}
