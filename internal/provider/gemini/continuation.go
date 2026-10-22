package gemini

// Partial UI deltas lack qualified signed part boundaries and cannot be replayed.
func (*Adapter) OwnsAssistantContent() bool { return true }
