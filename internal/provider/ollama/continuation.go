package ollama

// Only a qualified complete assistant turn enters the continuation journal.
func (*Adapter) OwnsAssistantContent() bool { return true }
