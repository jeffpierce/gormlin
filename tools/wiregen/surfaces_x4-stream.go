package main

func init() {
	surfaces = append(surfaces,
		Surface{
			Name: "conversation",
			Pkg:  seamPkg,
			Roots: []string{"ConversationCatalogQuery", "ConversationCatalog", "SurfaceEndpoint",
				"NewConversationCommand", "NewAgentConversationCommand", "RenameConversationCommand", "ResumeConversationCommand",
				"PromoteConversationCommand", "DetachConversationCommand", "DuplicateConversationCommand", "ConversationTabPreferenceCommand",
				"ConversationHydrateRequest", "ConversationHydrationReply", "ConversationHistoryRequest", "ConversationHistoryPage",
				"ConversationFramesRequest", "ConversationFramePage", "ViewerFramePage",
				"ConversationAckRequest", "ConversationAckReply"},
			Schemas: []string{"SchemaConversationCatalog", "SchemaConversationNew", "SchemaAgentConversationNew", "SchemaConversationRename",
				"SchemaConversationResume", "SchemaConversationPromote", "SchemaConversationDetach", "SchemaConversationDuplicate",
				"SchemaConversationTabPreference", "SchemaConversationHydrate", "SchemaConversationHistory", "SchemaConversationFrames", "SchemaViewerFramePage", "SchemaConversationAck"},
			Open: []string{"OpaqueID"},
		},
		Surface{
			Name: "conversationInbox",
			Pkg:  seamPkg,
			Roots: []string{"InboxSubmitRequest", "InboxMutation", "InboxRemoveRequest", "InboxListRequest", "InboxItemReply", "InboxListReply",
				"ConversationStopRequest", "ConversationStopReply"},
			Schemas: []string{"SchemaInboxSubmit", "SchemaInboxEdit", "SchemaInboxRemove", "SchemaInboxList", "SchemaConversationStop"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "wireDetail",
			Pkg:     seamPkg,
			Roots:   []string{"TranscriptLoadRequest", "TranscriptPage", "MessageCancelRequest", "MessageCancelReply"},
			Schemas: []string{"SchemaTranscriptLoad", "SchemaTranscriptLoadPage", "SchemaMessageCancel"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "streamDelta",
			Pkg:     seamPkg,
			Roots:   []string{"PageStreamEvent"},
			Schemas: []string{"SchemaStreamEvent"},
			Open:    []string{"OpaqueID"},
		},
	)
}
