package conversation

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// conversationFacts is one conversation as its transcript file states it:
// owner, head, and the last-wins fact lines (title, lineage).
type conversationFacts struct {
	ConversationID, StandingAgentID seam.OpaqueID
	HeadID                          seam.OpaqueID
	Generation                      int
	CreatedAt                       time.Time
	// UpdatedAt is the last turn activity, or CreatedAt before the first turn.
	UpdatedAt          time.Time
	MessageCount       int
	SpawnedChild       bool // display provenance only, never an authorization decision
	Title, TitleSource string
	MetadataRevision   int64
	Root               seam.OpaqueID
	Parent, BranchHead *seam.OpaqueID
}

// dispatchFacts is the in-process view of one accepted operation.
type dispatchFacts struct {
	Found, Active      bool
	State              string
	ConversationID     seam.OpaqueID
	ExpectedHeadID     seam.OpaqueID
	ExpectedGeneration int
	Command            *seam.SendCommand
}
