package seam

import "context"

const ProviderProbeOutcomeSchema = "gormlin.provider.probe.outcome.v1"

type ProviderProbeOutcomeRequest struct {
	CommandID OpaqueID `json:"command_id"`
	AccountID string   `json:"account_id"`
}

type ProviderProbeOutcomeReply struct {
	SchemaVersion string   `json:"schema_version"`
	CommandID     OpaqueID `json:"command_id"`
	AccountID     string   `json:"account_id"`
	// Missing transient history is unavailable, never inferred from settings.
	Available bool               `json:"available"`
	Report    *CompatProbeReport `json:"report,omitempty"`
}

type ProviderProbeOutcomeReader interface {
	ReadProviderProbeOutcome(context.Context, ProviderProbeOutcomeRequest) (ProviderProbeOutcomeReply, error)
}
