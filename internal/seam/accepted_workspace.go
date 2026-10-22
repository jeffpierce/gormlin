package seam

// AcceptedWorkspace captures the conversation selector revision and the
// effective path/source chosen at message admission. Older accepted records
// may omit the field for replay compatibility.
type AcceptedWorkspace struct {
	ConversationID OpaqueID `json:"conversation_id"`
	Revision       int64    `json:"revision"`
	Path           string   `json:"path"`
	Source         string   `json:"source"`
}
