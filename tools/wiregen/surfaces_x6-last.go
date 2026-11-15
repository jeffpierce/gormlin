package main

const bridgePkg = "github.com/jeffpierce/gormlin/internal/hostwire"

func init() {
	// The message events and the frames that carry them. The frame payload is
	// the union of the event bodies the journal stores and the page reads.
	for i := range surfaces {
		if surfaces[i].Name == "conversation" {
			surfaces[i].Roots = append(surfaces[i].Roots, "Accepted", "Result", "ErrorEvent", "ChildResultEvent", "WorkQueuedEvent", "PageStreamEvent", "ContextNoticePayload",
				"OrphanReleaseReply", "NativeOrphanReleaseReply", "InboxChangedEvent")
			surfaces[i].Unions = append(surfaces[i].Unions, Union{
				Field: "ConversationFrame.payload", Name: "ConversationFramePayload",
				Members: []string{"Accepted", "Result", "ErrorEvent", "ChildResultEvent", "WorkQueuedEvent", "PageStreamEvent", "ContextNoticePayload",
					"OrphanReleaseReply", "NativeOrphanReleaseReply", "InboxChangedEvent"},
			})
		}
	}
	surfaces = append(surfaces,
		Surface{
			Name:    "messageEvents",
			Pkg:     seamPkg,
			Roots:   []string{"Accepted", "Result", "ErrorEvent", "StartupStatus"},
			Schemas: []string{"SchemaAccepted", "SchemaResult", "SchemaErrorEvent", "SchemaStartupStatus"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name: "hostEvents",
			Pkg:  bridgePkg,
			Roots: []string{"HostReady", "ConfigFileStatus", "BridgeErrorPayload", "WindowControlEvent", "WindowControlReply",
				"ShellContextMenuNotice", "ShellContextMenuCommand"},
			Schemas: []string{"SchemaConfigFileStatus", "SchemaHostReady", "SchemaShellContextMenuNotice", "SchemaShellContextMenuCommand"},
			Open:    []string{"OpaqueID"},
		},
	)
	for i := range surfaces {
		if surfaces[i].Name == "providers" {
			surfaces[i].Roots = append(surfaces[i].Roots, "ProviderModelRemove", "ProviderModelRemoveReply")
			surfaces[i].Schemas = append(surfaces[i].Schemas, "ProviderModelRemoveSchema")
		}
	}
}
