package seam

// InboxAgentMessage identifies a standing agent's message independently of its text.
type InboxAgentMessage struct {
	SenderID   OpaqueID `json:"sender_id"`
	SenderName string   `json:"sender_name"`
	TargetID   OpaqueID `json:"target_id"`
	Urgency    string   `json:"urgency"`
}
