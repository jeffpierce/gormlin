package seam

// Conversation is the conversation container's current coordinate.
type Conversation struct {
	ConversationID  OpaqueID
	HeadID          OpaqueID
	Generation      int
	StandingAgentID OpaqueID
}

// Commit is what a successful CommitCompleted minted.
type Commit struct {
	HeadID     OpaqueID
	Generation int
}
