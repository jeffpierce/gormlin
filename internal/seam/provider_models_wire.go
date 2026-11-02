package seam

import "time"

const (
	ProviderModelsReadSchema    = "gormlin.provider.models.read.v1"
	ProviderModelsRefreshSchema = "gormlin.provider.models.refresh.v1"
)

// Wire shapes of gormlin.provider.models.read.v1 and
// gormlin.provider.models.refresh.v1. internal/modeldiscovery aliases the
// observation, snapshot and outcome types so the coordinator and the page share
// one definition.

// ModelOutcome is the result of one discovery attempt.
type ModelOutcome string

const (
	ModelOutcomeSuccess     ModelOutcome = "success"
	ModelOutcomeFailed      ModelOutcome = "failed"
	ModelOutcomeUnavailable ModelOutcome = "unavailable"
)

// ModelObservation is one discovery attempt. The bridge sends inventory only in
// a snapshot's LastSuccess; a refresh receipt and LatestAttempt carry metadata
// without Models, even when that same attempt succeeded.
type ModelObservation struct {
	ID                    OpaqueID              `json:"observation_id"`
	StartedAt             time.Time             `json:"started_at"`
	FinishedAt            *time.Time            `json:"finished_at,omitempty"`
	ConfigurationRevision uint64                `json:"configuration_revision"`
	Binding               BindingCoordinate     `json:"binding"`
	CredentialReference   CredentialReferenceID `json:"credential_reference"`
	CredentialGeneration  int64                 `json:"credential_generation"`
	Outcome               ModelOutcome          `json:"outcome"`
	Cause                 string                `json:"cause"`
	Models                []ProviderModel       `json:"models,omitempty"`
	ModelCount            int                   `json:"model_count"`
	ProviderRequestID     string                `json:"provider_request_id,omitempty"`
}

// ModelSnapshot is relative to ObservedConfigurationRevision, never a perpetual
// readiness assertion. Refreshing is local activity, not a persisted live flag.
type ModelSnapshot struct {
	RequestedBinding              BindingCoordinate `json:"requested_binding"`
	ObservedConfigurationRevision uint64            `json:"observed_configuration_revision"`
	Current                       bool              `json:"current"`
	Refreshing                    bool              `json:"refreshing"`
	Stale                         bool              `json:"stale"`
	LatestAttempt                 *ModelObservation `json:"latest_attempt,omitempty"`
	LastSuccess                   *ModelObservation `json:"last_success,omitempty"`
}

// ProviderModelsRequest names one exact binding. Refresh also carries the
// configuration revision the page observed; read leaves it out.
type ProviderModelsRequest struct {
	Binding          BindingCoordinate `json:"binding"`
	ExpectedRevision uint64            `json:"expected_revision,omitempty"`
}

// ProviderModelsReply answers both read and refresh; Refresh is set only for refresh.
type ProviderModelsReply struct {
	SchemaVersion string            `json:"schema_version"`
	Snapshot      ModelSnapshot     `json:"snapshot"`
	Refresh       *ModelObservation `json:"refresh,omitempty"`
}
