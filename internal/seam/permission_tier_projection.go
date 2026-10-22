package seam

// ConfigReadQuery is the optional payload for gormlin.config.read.v1. Its
// conversation_id scopes composer_permission_tier to the next turn's config.
type ConfigReadQuery struct {
	ConversationID OpaqueID `json:"conversation_id,omitempty"`
}
