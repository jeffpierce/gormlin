package seam

import "context"

// PolicyProviderContinuation is supplied only by the message host after leasing
// the exact current provider for the retained operation. It carries provenance,
// never a credential handle or material. Conversation qualifies semantic
// account/destination/model/payer against the original accepted configuration.
type PolicyProviderContinuation struct {
	SourceParkID          OpaqueID           `json:"source_park_id"`
	RulingCommandID       OpaqueID           `json:"ruling_command_id"`
	ConfigurationRevision ConfigRevision     `json:"configuration_revision"`
	NativeHome            NativeHomeAffinity `json:"native_home,omitzero"`
}

type PolicyProviderContinuationQualifier interface {
	QualifyPolicyProviderRuntime(context.Context, UsageAttribution, ConfigRevision, NativeHomeAffinity) error
}
