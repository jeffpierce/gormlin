package main

func init() {
	surfaces = append(surfaces,
		Surface{
			Name:    "conversationArchive",
			Pkg:     seamPkg,
			Roots:   []string{"ConversationArchiveCommand", "ConversationArchiveReply", "ArchivedConversationList"},
			Schemas: []string{"SchemaConversationArchive", "SchemaConversationUnarchive", "SchemaConversationDelete", "SchemaConversationArchived"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "conversationWorkspace",
			Pkg:     seamPkg,
			Roots:   []string{"ConversationWorkspaceScope", "ConversationWorkspaceRequest", "ConversationWorkspaceReadReply", "ConversationWorkspaceSetReply"},
			Schemas: []string{"SchemaConversationWorkspace"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "conversationNotice",
			Pkg:     seamPkg,
			Roots:   []string{"ConversationNoticeRecordRequest", "ConversationNoticeListRequest", "ConversationNoticeRecordReply", "ConversationNoticeListReply"},
			Schemas: []string{"SchemaNoticeRecord", "SchemaNoticeList"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "childResult",
			Pkg:     seamPkg,
			Roots:   []string{"ChildResultReadRequest", "ChildResultObservation", "ChildResultNavigation", "ChildResultCaptureRefusalPage", "ChildResultInput", "ChildResultLabel", "ChildResultLabelsRequest", "ChildResultLabelsReply"},
			Schemas: []string{"ChildResultObservationSchema", "ChildResultNavigationSchema", "ChildResultCaptureRefusalSchema", "ChildResultLabelSchema", "ChildResultLabelsSchema", "ChildResultInputSchema", "ChildResultDeliveryShape"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "contextStatus",
			Pkg:     seamPkg,
			Roots:   []string{"ContextStatusRequest", "ContextStatusReply"},
			Schemas: []string{"SchemaContextStatus"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "turnRoute",
			Pkg:     seamPkg,
			Roots:   []string{"TurnRouteQuery", "TurnRouteReply"},
			Schemas: []string{"SchemaConversationTurnRoutes"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "conversationBranch",
			Pkg:     seamPkg,
			Roots:   []string{"BranchConversationCommand", "ConversationMutation"},
			Schemas: []string{"SchemaConversationBranch"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name: "conversationContinuity",
			Pkg:  seamPkg,
			Roots: []string{"ConversationSelectionCommand", "ConversationSelectionReply", "WindowConversationStateCommand", "WindowConversationStateReply",
				"AgentRouteQuery", "SelectAgentRouteCommand", "AgentRouteReadReply", "AgentRouteSelectReply"},
			Schemas: []string{"SchemaConversationSelection", "SchemaAgentRoute", "SchemaConversationWindowState"},
			Open:    []string{"OpaqueID"},
		},
	)
}
