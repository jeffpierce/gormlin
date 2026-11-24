package main

const routingPkg = "github.com/jeffpierce/gormlin/internal/routing"

func init() {
	surfaces = append(surfaces,
		Surface{
			Name:  "routeModelChoice",
			Pkg:   seamPkg,
			Roots: []string{"RouteModelIntent"},
			Open:  []string{"OpaqueID", "CredentialReferenceID"},
		},
		Surface{
			Name:    "conversationModelChoice",
			Pkg:     seamPkg,
			Roots:   []string{"ConversationModelChoiceRequest", "ConversationModelChoiceReply"},
			Schemas: []string{"SchemaConversationModelChoice"},
			Open:    []string{"OpaqueID", "CredentialReferenceID"},
		},
		Surface{
			Name:    "routePools",
			Pkg:     routingPkg,
			Roots:   []string{"PoolsRequest", "PoolsReply"},
			Schemas: []string{"SchemaPools"},
			Open:    []string{"OpaqueID", "CredentialReferenceID"},
		},
		Surface{
			Name:    "nativeCatalog",
			Pkg:     seamPkg,
			Roots:   []string{"NativeCatalogQuery", "NativeCatalogCommand", "NativeCatalogOffer"},
			Schemas: []string{"SchemaNativeCatalog", "SchemaNativeRefresh"},
			Open:    []string{"OpaqueID", "CredentialReferenceID"},
		},
		Surface{
			Name: "teams",
			Pkg:  seamPkg,
			Roots: []string{
				"TeamsReadQuery", "TeamsSendCommand", "TeamsMarkReadCommand", "TeamsRecoverCommand",
				"TeamsProjection", "TeamsSendReply", "TeamsMarkReadReply", "TeamsRecoverReply",
				"TeamsChannelListQuery", "TeamsChannelList", "TeamsChannelCommand", "TeamsChannelMutation",
			},
			Schemas: []string{"SchemaTeamsRead", "SchemaTeamsSend", "SchemaTeamsMarkRead", "SchemaTeamsRecover", "SchemaTeamsChannelsList", "SchemaTeamsChannelsManage"},
			Open:    []string{"OpaqueID", "CredentialReferenceID"},
		},
		Surface{
			Name: "recovery",
			Pkg:  seamPkg,
			Roots: []string{
				"RecoveryInspectRequest", "RecoveryInspectReply", "RecoveryContinueRequest", "RecoveryContinueReply",
				"RecoveryPreviewRequest", "RecoveryPreviewReply", "RecoveryAdoptRequest", "RecoveryAdoptReply", "RecoveryStopRequest", "RecoveryStopReply",
			},
			Schemas: []string{"SchemaRecoveryInspect", "SchemaRecoveryContinue", "SchemaRecoveryPreview", "SchemaRecoveryAdopt", "SchemaRecoveryStop"},
			Open:    []string{"OpaqueID", "CredentialReferenceID"},
		},
	)
}
