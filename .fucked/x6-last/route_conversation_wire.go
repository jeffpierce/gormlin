package bridge

// conversationWireSchemas are the conversation-route replies whose page types
// are generated from Go (tools/wiregen), so they encode through OutboundWire.
// Schemas are added here as their surface migrates.
var conversationWireSchemas = map[string]struct{}{
	SchemaConversationArchive:       {},
	SchemaConversationUnarchive:     {},
	SchemaConversationDelete:        {},
	SchemaConversationArchived:      {},
	SchemaNoticeRecord:              {},
	SchemaNoticeList:                {},
	SchemaConversationBranch:        {},
	SchemaNativeCatalog:             {},
	SchemaNativeRefresh:             {},
	SchemaConversationCatalog:       {},
	SchemaConversationNew:           {},
	SchemaConversationRename:        {},
	SchemaAgentConversationNew:      {},
	SchemaConversationResume:        {},
	SchemaConversationPromote:       {},
	SchemaConversationDetach:        {},
	SchemaConversationDuplicate:     {},
	SchemaConversationTabPreference: {},
	SchemaConversationHydrate:       {},
	SchemaConversationFrames:        {},
	SchemaConversationAck:           {},
	SchemaInboxSubmit:               {},
	SchemaInboxEdit:                 {},
	SchemaInboxRemove:               {},
	SchemaInboxList:                 {},
	SchemaConversationStop:          {},
}

func conversationOutbound(schema, correlationID string, body any) (string, any) {
	if _, ok := conversationWireSchemas[schema]; ok {
		return OutboundWire(KindReply, schema, correlationID, body)
	}
	return Outbound(KindReply, schema, correlationID, body)
}
