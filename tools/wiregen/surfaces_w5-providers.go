package main

func init() {
	surfaces = append(surfaces,
		Surface{
			Name: "providers",
			Pkg:  seamPkg,
			Roots: []string{
				"ProviderTopology", "ProviderProbeOutcomeRequest", "ProviderProbeOutcomeReply",
				"ProviderAccountUpdate", "ProviderAccountUpdateReply", "ProviderAccountSignIn", "ProviderAccountSignInReply",
				"ProviderRouteEnrollment", "ProviderRouteEnrollmentReply", "ProviderEnrollment", "ProviderEnrollmentReply",
				"ConnectionCancelRequest", "ConnectionCancelReply",
				"ProviderModelsRequest", "ProviderModelsReply",
				"SourceModelsRequest", "SourceModelsReply",
				"CredentialDiscoveryRequest", "CredentialDiscoverySnapshot",
				"CodexInstallRequest", "CodexInstallObservation",
				"ClaudeCodeInstallCommand", "ClaudeCodeInstallReply", "ClaudeCodeSignInCommand", "ClaudeCodeSignInReply",
				"APIKeyConnectCommand", "APIKeyConnectReply", "CompatPresetsRequest", "CompatPresetsReply",
			},
			Schemas: []string{
				"ProviderProbeOutcomeSchema", "ProviderTopologySchema", "ProviderAccountUpdateSchema", "ProviderAccountSignInSchema", "ProviderRouteEnrollmentSchema",
				"ProviderModelsReadSchema", "ProviderModelsRefreshSchema", "SourceModelsSchema", "CredentialDiscoverySchema",
				"CodexInstallSchema", "ClaudeCodeInstallSchema", "ClaudeCodeSignInSchema", "ClaudeCodeInstallCommandLine", "OnboardingAPIKeySchema", "CompatPresetsSchema",
			},
			Open: []string{"OpaqueID", "CredentialReferenceID"},
		},
		Surface{
			Name:    "onboardingLocal",
			Pkg:     seamPkg,
			Roots:   []string{"LocalModelQuery", "LocalModelCommand", "LocalModelSnapshot", "LocalModelSetupJob", "LocalModelSetupJobsPage"},
			Schemas: []string{"OnboardingLocalModelsSchema"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "onboardingWorkspace",
			Pkg:     seamPkg,
			Roots:   []string{"RepositoryRequest", "WorkspaceSnapshot"},
			Schemas: []string{"OnboardingWorkspaceSchema"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:  "expectedBinding",
			Pkg:   seamPkg,
			Roots: []string{"BindingIntent"},
			Open:  []string{"OpaqueID"},
		},
	)
}
