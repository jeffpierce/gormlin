package seam

import "time"

// ContextCheckpointFact is host-read metadata about a qualified saved checkpoint.
// It cannot contain summary, transcript, keyframe or tool-result bodies.
type ContextCheckpointFact struct {
	ID                     OpaqueID
	ConversationID         OpaqueID
	CreatedByOperationID   OpaqueID
	CreatedAt              time.Time
	Method                 string
	Trigger                string
	CoveredGeneration      int
	WorkingOperationID     OpaqueID
	CoveredWorkingSequence uint64
}

func (c ContextCheckpoint) HostFact() *ContextCheckpointFact {
	return &ContextCheckpointFact{ID: c.ID, ConversationID: c.ConversationID,
		CreatedByOperationID: c.CreatedByOperationID, CreatedAt: c.CreatedAt, Method: c.Method, Trigger: c.Trigger,
		CoveredGeneration: c.CoveredGeneration, WorkingOperationID: c.WorkingOperationID, CoveredWorkingSequence: c.CoveredWorkingSequence}
}
