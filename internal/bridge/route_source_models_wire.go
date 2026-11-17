package bridge

import "github.com/jeffpierce/gormlin/internal/seam"

// Provider wire roots alias the existing authorities for the single generated surface.
type (
	ProviderModelRemove          = seam.ProviderModelRemove
	ProviderModelRemoveReply     = seam.ProviderModelRemoveReply
	ProviderTopology             = seam.ProviderTopology
	ProviderProbeOutcomeRequest  = seam.ProviderProbeOutcomeRequest
	ProviderProbeOutcomeReply    = seam.ProviderProbeOutcomeReply
	ProviderAccountUpdate        = seam.ProviderAccountUpdate
	ProviderAccountUpdateReply   = seam.ProviderAccountUpdateReply
	ProviderAccountSignIn        = seam.ProviderAccountSignIn
	ProviderAccountSignInReply   = seam.ProviderAccountSignInReply
	ProviderRouteEnrollment      = seam.ProviderRouteEnrollment
	ProviderRouteEnrollmentReply = seam.ProviderRouteEnrollmentReply
	ProviderEnrollment           = seam.ProviderEnrollment
	ProviderEnrollmentReply      = seam.ProviderEnrollmentReply
	ConnectionCancelRequest      = seam.ConnectionCancelRequest
	ConnectionCancelReply        = seam.ConnectionCancelReply
	ProviderModelsRequest        = seam.ProviderModelsRequest
	ProviderModelsReply          = seam.ProviderModelsReply
	SourceModelsRequest          = seam.SourceModelsRequest
	SourceModelsReply            = seam.SourceModelsReply
	CredentialDiscoveryRequest   = seam.CredentialDiscoveryRequest
	CredentialDiscoverySnapshot  = seam.CredentialDiscoverySnapshot
	CodexInstallRequest          = seam.CodexInstallRequest
	CodexInstallObservation      = seam.CodexInstallObservation
	ClaudeCodeInstallCommand     = seam.ClaudeCodeInstallCommand
	ClaudeCodeSignInCommand      = seam.ClaudeCodeSignInCommand
	APIKeyConnectCommand         = seam.APIKeyConnectCommand
	APIKeyConnectReply           = seam.APIKeyConnectReply
	CompatPresetsRequest         = seam.CompatPresetsRequest
	CompatPresetsReply           = seam.CompatPresetsReply
)

const (
	ProviderModelRemoveSchema     = seam.ProviderModelRemoveSchema
	ProviderProbeOutcomeSchema    = seam.ProviderProbeOutcomeSchema
	ProviderTopologySchema        = seam.ProviderTopologySchema
	ProviderAccountUpdateSchema   = seam.ProviderAccountUpdateSchema
	ProviderAccountSignInSchema   = seam.ProviderAccountSignInSchema
	ProviderRouteEnrollmentSchema = seam.ProviderRouteEnrollmentSchema
	ProviderModelsReadSchema      = seam.ProviderModelsReadSchema
	ProviderModelsRefreshSchema   = seam.ProviderModelsRefreshSchema
	SourceModelsSchema            = seam.SourceModelsSchema
	CredentialDiscoverySchema     = seam.CredentialDiscoverySchema
	CodexInstallSchema            = seam.CodexInstallSchema
	ClaudeCodeInstallSchema       = seam.ClaudeCodeInstallSchema
	ClaudeCodeSignInSchema        = seam.ClaudeCodeSignInSchema
	ClaudeCodeInstallCommandLine  = seam.ClaudeCodeInstallCommandLine
	OnboardingAPIKeySchema        = seam.OnboardingAPIKeySchema
	CompatPresetsSchema           = seam.CompatPresetsSchema
)
