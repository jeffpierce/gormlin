package seam

import "time"

// ContextPreparationNoEffect records an actual empty source-plan outcome for
// one detached request. It is not a checkpoint or a provider measurement.
type ContextPreparationNoEffect struct {
	Target     ContextCheckpointTarget
	ObservedAt time.Time
	Manual     bool
}
