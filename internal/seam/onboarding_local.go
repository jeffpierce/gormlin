package seam

import "context"

const OnboardingLocalModelsSchema = "gormlin.onboarding.local-models.v1"

// LocalModel is the redacted, host-observed Ollama inventory shape. Remote
// fields are retained so the UI cannot mistake a routed model for a local one.
type LocalModel struct {
	ID          string `json:"id"`
	Digest      string `json:"digest,omitempty"`
	RemoteModel string `json:"remote_model,omitempty"`
	RemoteHost  string `json:"remote_host,omitempty"`
}

type LocalModelOperation struct {
	OperationID    string `json:"operation_id"`
	Kind           string `json:"kind,omitempty"`
	Stage          string `json:"stage,omitempty"`
	ModelBindingID string `json:"model_binding_id,omitempty"`
	Model          string `json:"model"`
	Status         string `json:"status"`
	Completed      int64  `json:"completed,omitempty"`
	Total          int64  `json:"total,omitempty"`
	Digest         string `json:"digest,omitempty"`
	Cause          string `json:"cause,omitempty"`
	Endpoint       string `json:"endpoint"`
	ConfigRevision uint64 `json:"config_revision"`
	ObservedAt     string `json:"observed_at"`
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
	Platform         string   `json:"platform"`
	EndpointScope    string   `json:"endpoint_scope"`
	InstallState     string   `json:"install_state"`
	DaemonState      string   `json:"daemon_state"`
	EmbeddingState   string   `json:"embedding_state"`
	ConfiguredModel  string   `json:"configured_model"`
	Digest           string   `json:"digest,omitempty"`
	Cause            string   `json:"cause,omitempty"`
	MinimumOS        string   `json:"minimum_os,omitempty"`
	InstallAvailable bool     `json:"install_available"`
	InstallEffects   []string `json:"install_effects"`
	AppPath          string   `json:"-"`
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
	StartPull(context.Context, string, uint64, string, string) (LocalModelSnapshot, error)
	StartEmbeddingSetup(context.Context, string) (LocalModelSnapshot, error)
	Cancel(context.Context, string) (LocalModelSnapshot, error)
	Owner() OpaqueID
	Close()
}
