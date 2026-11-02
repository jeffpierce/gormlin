package seam

import "time"

// HostLoginEnvironment is the value-only login-shell environment capture.
type HostLoginEnvironment struct {
	State              string   `json:"state"`
	Shell              string   `json:"shell"`
	Cause              string   `json:"cause"`
	ExitCode           int      `json:"exit_code"`
	InitialWaitExpired bool     `json:"initial_wait_expired"`
	Late               bool     `json:"late"`
	Added              int      `json:"added"`
	PathEntriesAdded   int      `json:"path_entries_added"`
	CredentialNames    []string `json:"credential_names"`
	ElapsedMS          int64    `json:"elapsed_ms"`
}

// HostProviderRuntimeState says whether the provider runtime is composed yet.
type HostProviderRuntimeState string

const (
	HostProvidersStarting HostProviderRuntimeState = "starting"
	HostProvidersRunning  HostProviderRuntimeState = "running"
)

// HostProviderResource is one provider route resource and its pins and leases.
type HostProviderResource struct {
	RouteInstanceID string `json:"route_instance_id"`
	Generation      int    `json:"generation"`
	Active          bool   `json:"active"`
	State           string `json:"state"`
	CandidatePins   int    `json:"candidate_pins"`
	LeaseCount      int    `json:"lease_count"`
	RetirementCause string `json:"retirement_cause"`
}

// HostUnavailableRoute is a route the active configuration could not prepare.
type HostUnavailableRoute struct {
	RouteInstanceID OpaqueID  `json:"route_instance_id"`
	AccountID       OpaqueID  `json:"account_id"`
	RouteTypeID     OpaqueID  `json:"route_type_id"`
	Generation      int       `json:"generation"`
	Stage           string    `json:"stage"`
	Cause           string    `json:"cause"`
	ValidationRule  string    `json:"validation_rule,omitempty"`
	Message         string    `json:"message"`
	CommandID       OpaqueID  `json:"command_id"`
	ObservedAt      time.Time `json:"observed_at"`
}

// HostProviderRuntime is the composed provider runtime registry state.
type HostProviderRuntime struct {
	ConfigurationRevision uint64                 `json:"configuration_revision"`
	Closed                bool                   `json:"closed"`
	PublicationPending    bool                   `json:"publication_pending"`
	CandidateCount        int                    `json:"candidate_count"`
	ResourceCount         int                    `json:"resource_count"`
	Resources             []HostProviderResource `json:"resources"`
	UnavailableRoutes     []HostUnavailableRoute `json:"unavailable_routes"`
}

// HostProvidersDiagnostics is the provider runtime, or why it is not up yet.
type HostProvidersDiagnostics struct {
	State   HostProviderRuntimeState `json:"state"`
	Cause   string                   `json:"cause,omitempty"`
	Runtime *HostProviderRuntime     `json:"runtime,omitempty"`
}

// HostObservationError is why one diagnostic observation could not be made.
// Reason is a short Gormlin code; Code, Message and Cause come from a typed
// error; CauseType names the Go type of an untyped one.
type HostObservationError struct {
	Reason    string           `json:"reason,omitempty"`
	Code      Code             `json:"code,omitempty"`
	Message   string           `json:"message,omitempty"`
	Cause     *UnderlyingCause `json:"cause,omitempty"`
	CauseType string           `json:"cause_type,omitempty"`
}

// HostNativeBinaryDiagnostic is one observed Codex executable and its version.
type HostNativeBinaryDiagnostic struct {
	Executable string `json:"executable"`
	Version    string `json:"version,omitempty"`
	Cause      string `json:"cause,omitempty"`
	Observing  bool   `json:"observing"`
	ObservedAt string `json:"observed_at,omitempty"`
}

// HostCodexDiagnostics is the Codex executables the host knows and their versions.
type HostCodexDiagnostics struct {
	Executables  []string                     `json:"executables"`
	Observations []HostNativeBinaryDiagnostic `json:"observations"`
}

// HostCredentialResolverReceipt is one credential resolution outcome:
// references and generations only, never material.
type HostCredentialResolverReceipt struct {
	ReceiptID          string     `json:"receipt_id"`
	Action             string     `json:"action"`
	CommandID          string     `json:"command_id,omitempty"`
	ReferenceID        string     `json:"credential_reference_id,omitempty"`
	AccountID          string     `json:"account_id,omitempty"`
	SourceID           string     `json:"source_id,omitempty"`
	RouteInstanceID    string     `json:"route_instance_id,omitempty"`
	RouteTypeID        string     `json:"route_type_id,omitempty"`
	ConfigRevision     string     `json:"config_revision"`
	SourceRevision     int64      `json:"source_revision,omitempty"`
	ReferenceRevision  int64      `json:"reference_revision,omitempty"`
	GrantRevision      int64      `json:"grant_revision,omitempty"`
	Generation         *int64     `json:"generation,omitempty"`
	ResolverRevision   int64      `json:"resolver_revision,omitempty"`
	EffectiveAuthClass AuthClass  `json:"effective_auth_class,omitempty"`
	Outcome            string     `json:"outcome"`
	ObservationID      string     `json:"observation_id,omitempty"`
	HoldID             string     `json:"hold_id,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
	ExpiresAt          *time.Time `json:"expires_at,omitempty"`
	PinID              string     `json:"pin_id,omitempty"`
	PinRevision        int64      `json:"pin_revision,omitempty"`
	Redaction          Redaction  `json:"redaction"`
}

// HostComponentsDiagnostics is the host runtime components: configuration
// revision, startup, login environment, providers, Codex and credential sources.
type HostComponentsDiagnostics struct {
	ConfigurationRevision uint64                   `json:"configuration_revision"`
	Startup               StartupStatus            `json:"startup"`
	DebugModules          []string                 `json:"debug_modules"`
	LoggingLevel          string                   `json:"logging_level"`
	LoginEnvironment      *HostLoginEnvironment    `json:"login_environment,omitempty"`
	Providers             HostProvidersDiagnostics `json:"providers"`

	// The remaining fields are present once the provider runtime is composed.
	Codex                      *HostCodexDiagnostics           `json:"codex,omitempty"`
	CredentialSources          []DiscoveredCredentialSource    `json:"credential_sources"`
	CredentialSourcesObserved  string                          `json:"credential_sources_observed_at,omitempty"`
	CredentialSourcesObserving bool                            `json:"credential_sources_observing"`
	CredentialSourcesError     *HostObservationError           `json:"credential_sources_error,omitempty"`
	CredentialResolvers        []HostCredentialResolverReceipt `json:"credential_resolvers"`
	CredentialResolversError   *HostObservationError           `json:"credential_resolvers_error,omitempty"`
}
