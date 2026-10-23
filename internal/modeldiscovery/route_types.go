package modeldiscovery

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RouteCoordinate names one configured route without selecting or creating a
// model binding. CredentialReference is an identity, never credential material.
type RouteCoordinate struct {
	AccountID           seam.OpaqueID              `json:"account_id"`
	RouteInstanceID     seam.OpaqueID              `json:"route_instance_id"`
	RouteTypeID         seam.OpaqueID              `json:"route_type_id"`
	RouteGeneration     int                        `json:"route_generation"`
	CredentialReference seam.CredentialReferenceID `json:"credential_reference_id"`
}

type RouteObservation struct {
	ID                    seam.OpaqueID                 `json:"observation_id"`
	StartedAt             time.Time                     `json:"started_at"`
	FinishedAt            *time.Time                    `json:"finished_at,omitempty"`
	ConfigurationRevision uint64                        `json:"configuration_revision"`
	Route                 RouteCoordinate               `json:"route"`
	CredentialGeneration  int64                         `json:"credential_generation"`
	Outcome               Outcome                       `json:"outcome"`
	Cause                 string                        `json:"cause"`
	ModelAvailability     *ModelAvailabilityObservation `json:"model_availability,omitempty"`
	Models                []seam.ProviderModel          `json:"models,omitempty"`
	ModelCount            int                           `json:"model_count"`
	ProviderRequestID     string                        `json:"provider_request_id,omitempty"`
}

// ModelAvailabilityObservation records send-derived evidence inside the
// existing route inventory store. It carries no provider body or credential.
type ModelAvailabilityObservation struct {
	OperationID seam.OpaqueID `json:"operation_id"`
	ModelID     string        `json:"model_id"`
	State       string        `json:"state"`
	HTTPStatus  int           `json:"http_status"`
	Cause       string        `json:"cause"`
	Applied     bool          `json:"applied"`
}

// RouteSnapshot distinguishes a current observed empty list from an
// unavailable route and from historical or interrupted inventory.
type RouteSnapshot struct {
	RequestedRoute                 RouteCoordinate   `json:"requested_route"`
	RequestedConfigurationRevision uint64            `json:"requested_configuration_revision"`
	ObservedConfigurationRevision  uint64            `json:"observed_configuration_revision"`
	Current                        bool              `json:"current"`
	Refreshing                     bool              `json:"refreshing"`
	Stale                          bool              `json:"stale"`
	LatestAttempt                  *RouteObservation `json:"latest_attempt,omitempty"`
	LastSuccess                    *RouteObservation `json:"last_success,omitempty"`
	runtimeCredentialGeneration    int64
}
