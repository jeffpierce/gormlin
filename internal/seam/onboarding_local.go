package seam

import "context"

const OnboardingLocalModelsSchema = "gormlin.onboarding.local-models.v1"

// LocalModelAction names what a local-model request asks for. The queries are
// read and read_setup; the commands are pull, cancel and install_and_pull_embedding.
type LocalModelAction string

const (
	LocalModelActionRead           LocalModelAction = "read"
	LocalModelActionReadSetup      LocalModelAction = "read_setup"
	LocalModelActionPull           LocalModelAction = "pull"
	LocalModelActionCancel         LocalModelAction = "cancel"
	LocalModelActionEmbeddingSetup LocalModelAction = "install_and_pull_embedding"
)

// LocalModelQuery is the page's read request. read_setup takes no binding.
type LocalModelQuery struct {
	Action         LocalModelAction `json:"action"`
	OperationID    string           `json:"operation_id,omitempty"`
	ModelBindingID string           `json:"model_binding_id,omitempty"`
}

// LocalModelCommand is the page's pull, cancel or embedding-setup command. Pull
// needs command_id and model; cancel needs operation_id; embedding setup takes
// command_id only.
type LocalModelCommand struct {
	Action         LocalModelAction `json:"action"`
	CommandID      string           `json:"command_id,omitempty"`
	OperationID    string           `json:"operation_id,omitempty"`
	ModelBindingID string           `json:"model_binding_id,omitempty"`
	Model          string           `json:"model,omitempty"`
}

// LocalModel is the redacted, host-observed Ollama inventory shape. Remote
// fields are retained so the UI cannot mistake a routed model for a local one.
type LocalModel struct {
	ID          string `json:"id"`
	Digest      string `json:"digest,omitempty"`
	RemoteModel string `json:"remote_model,omitempty"`
	RemoteHost  string `json:"remote_host,omitempty"`
}

// LocalModelOperationKind says which local-model work an operation is.
type LocalModelOperationKind string

const (
	LocalModelPull           LocalModelOperationKind = "pull"
	LocalModelEmbeddingSetup LocalModelOperationKind = "embedding_setup"
)

// LocalModelOperationStatus is an operation's lifecycle state.
type LocalModelOperationStatus string

const (
	LocalModelQueued    LocalModelOperationStatus = "queued"
	LocalModelRunning   LocalModelOperationStatus = "running"
	LocalModelSucceeded LocalModelOperationStatus = "succeeded"
	LocalModelFailed    LocalModelOperationStatus = "failed"
	LocalModelCancelled LocalModelOperationStatus = "cancelled"
)

// LocalModelPlatform is the host platform the setup plan was made for.
type LocalModelPlatform string

const (
	LocalPlatformDarwin      LocalModelPlatform = "darwin"
	LocalPlatformWindows     LocalModelPlatform = "windows"
	LocalPlatformLinux       LocalModelPlatform = "linux"
	LocalPlatformUnsupported LocalModelPlatform = "unsupported"
)

// LocalModelEndpointScope says whether the configured endpoint is this machine.
type LocalModelEndpointScope string

const (
	LocalEndpointLocal    LocalModelEndpointScope = "local"
	LocalEndpointExternal LocalModelEndpointScope = "external"
	LocalEndpointInvalid  LocalModelEndpointScope = "invalid"
)

// LocalModelInstallState is the Ollama install state on this machine.
type LocalModelInstallState string

const (
	LocalInstallInstalled     LocalModelInstallState = "installed"
	LocalInstallMissing       LocalModelInstallState = "missing"
	LocalInstallIncomplete    LocalModelInstallState = "incomplete"
	LocalInstallUnavailable   LocalModelInstallState = "unavailable"
	LocalInstallNotApplicable LocalModelInstallState = "not_applicable"
	LocalInstallUnsupported   LocalModelInstallState = "unsupported"
)

// LocalModelDaemonState is whether the Ollama daemon answered.
type LocalModelDaemonState string

const (
	LocalDaemonReachable   LocalModelDaemonState = "reachable"
	LocalDaemonUnreachable LocalModelDaemonState = "unreachable"
	LocalDaemonPending     LocalModelDaemonState = "pending"
)

// LocalModelEmbeddingState is whether the configured embedding model is present.
type LocalModelEmbeddingState string

const (
	LocalEmbeddingPresent     LocalModelEmbeddingState = "present"
	LocalEmbeddingMissing     LocalModelEmbeddingState = "missing"
	LocalEmbeddingPending     LocalModelEmbeddingState = "pending"
	LocalEmbeddingUnavailable LocalModelEmbeddingState = "unavailable"
)

type LocalModelOperation struct {
	OperationID    string                    `json:"operation_id"`
	Kind           LocalModelOperationKind   `json:"kind,omitempty"`
	Stage          string                    `json:"stage,omitempty"`
	ModelBindingID string                    `json:"model_binding_id,omitempty"`
	Model          string                    `json:"model"`
	Status         LocalModelOperationStatus `json:"status"`
	Completed      int64                     `json:"completed"`
	Total          int64                     `json:"total"`
	Digest         string                    `json:"digest,omitempty"`
	Cause          string                    `json:"cause,omitempty"`
	Endpoint       string                    `json:"endpoint"`
	ConfigRevision uint64                    `json:"config_revision"`
	ObservedAt     string                    `json:"observed_at"`
}

type LocalModelSnapshot struct {
	SchemaVersion     string                `json:"schema_version"`
	ConfigRevision    uint64                `json:"config_revision"`
	Endpoint          string                `json:"endpoint"`
	ModelBindingID    string                `json:"model_binding_id,omitempty"`
	InventoryObserved bool                  `json:"inventory_observed"`
	ObservedAt        string                `json:"observed_at,omitempty"`
	InventoryError    string                `json:"inventory_error,omitempty"`
	OperationError    string                `json:"operation_error,omitempty"`
	SetupState        *LocalModelSetupState `json:"setup_state,omitempty"`
	Models            []LocalModel          `json:"models"`
	Operation         *LocalModelOperation  `json:"operation,omitempty"`
}

// LocalModelSetupState describes host-observed install, daemon, and embedding
// state. UI warnings come from the host's fixed per-OS plan, never navigator data.
type LocalModelSetupState struct {
	Platform         LocalModelPlatform       `json:"platform"`
	EndpointScope    LocalModelEndpointScope  `json:"endpoint_scope"`
	InstallState     LocalModelInstallState   `json:"install_state"`
	DaemonState      LocalModelDaemonState    `json:"daemon_state"`
	EmbeddingState   LocalModelEmbeddingState `json:"embedding_state"`
	ConfiguredModel  string                   `json:"configured_model"`
	Digest           string                   `json:"digest,omitempty"`
	Cause            string                   `json:"cause,omitempty"`
	MinimumOS        string                   `json:"minimum_os,omitempty"`
	InstallAvailable bool                     `json:"install_available"`
	InstallEffects   []string                 `json:"install_effects"`
	AppPath          string                   `json:"-"`
}

// LocalModelConfig reads the one canonical host configuration authority used
// by both Admin and onboarding. The endpoint is never accepted from a page.
type LocalModelConfig func(context.Context) (revision uint64, endpoint string, err error)

// LocalModelEmbeddingConfig reads the exact host-configured endpoint and model.
type LocalModelEmbeddingConfig func(context.Context) (revision uint64, endpoint, model string, err error)

// LocalModelTargetReader resolves an exact activated local-only provider
// binding. It never accepts an endpoint or model from the page.
type LocalModelTargetReader func(context.Context, string) (revision uint64, endpoint string, model string, err error)

type OnboardingLocalModels interface {
	Read(context.Context, string, string) (LocalModelSnapshot, error)
	ReadSetup(context.Context, string) (LocalModelSnapshot, error)
	StartPull(context.Context, string, string, string) (LocalModelSnapshot, error)
	StartEmbeddingSetup(context.Context, string) (LocalModelSnapshot, error)
	Cancel(context.Context, string) (LocalModelSnapshot, error)
	Close()
}
