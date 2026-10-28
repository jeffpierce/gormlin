package conversation

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Stubs for state that another wave B leaf owns. Each fails at the point of
// cause with the owner named; the join replaces the body with a call into the
// owner's file-backed code. Nothing here is a fallback.

// conversationFacts is one conversation as its transcript file states it:
// owner, head, and the last-wins fact lines (title, lineage).
type conversationFacts struct {
	ConversationID, StandingAgentID seam.OpaqueID
	HeadID                          seam.OpaqueID
	Generation                      int
	CreatedAt                       time.Time
	Title, TitleSource              string
	MetadataRevision                int64
	Root                            seam.OpaqueID
	Parent, BranchHead              *seam.OpaqueID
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
