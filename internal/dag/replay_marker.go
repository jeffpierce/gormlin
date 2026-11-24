package dag

import "github.com/jeffpierce/gormlin/internal/seam"

// runCreateReplayMarker is written in the same Jobs envelope as the run.
// It is evidence for one exact retained command intent, not a substitute for
// the command record or authority to repeat its effects.
type runCreateReplayMarker struct {
	IntentJobID string           `json:"intent_job_id"`
	PrincipalID seam.OpaqueID    `json:"principal_id"`
	CommandID   seam.OpaqueID    `json:"command_id"`
	Request     []byte           `json:"request"`
	Result      seam.DAGMutation `json:"result"`
}

type runControlReplayMarker struct {
	IntentGeneration uint64           `json:"intent_generation,omitempty"`
	IntentJobID      string           `json:"intent_job_id"`
	PrincipalID      seam.OpaqueID    `json:"principal_id"`
	CommandID        seam.OpaqueID    `json:"command_id"`
	Request          []byte           `json:"request"`
	Result           seam.DAGMutation `json:"result"`
	RecoveryActor    *replayActor     `json:"recovery_actor,omitempty"`
}
