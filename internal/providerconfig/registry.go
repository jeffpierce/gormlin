package providerconfig

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// SettingsKind selects one of the bounded non-secret settings schemas. Custom
// descriptors may supply a strict validator instead of one of these schemas.
type SettingsKind string

const (
	SettingsHTTP    SettingsKind = "http"
	SettingsProcess SettingsKind = "process"
	SettingsCustom  SettingsKind = "custom"
)

const (
	RouteTypeAnthropicSubscriptionMessages = "RT-ANTHROPIC-SUBSCRIPTION-MESSAGES"
	RouteTypeAnthropicAPIMessages          = "RT-ANTHROPIC-API-MESSAGES"
	RouteTypeAnthropicSubscriptionCLI      = "RT-ANTHROPIC-SUBSCRIPTION-CLI"
	RouteTypeOpenAIAPIHTTP                 = "RT-OPENAI-API-HTTP"
	RouteTypeOpenAISubscriptionAppServer   = "RT-OPENAI-SUBSCRIPTION-APPSERVER"
	RouteTypeOpenAISubscriptionResponses   = "RT-OPENAI-SUBSCRIPTION-RESPONSES"
	RouteTypeOllamaLocalProxy              = "RT-OLLAMA-LOCAL-PROXY"
	RouteTypeOllamaSubscriptionCloudHTTP   = "RT-OLLAMA-SUBSCRIPTION-CLOUD-HTTP"
	RouteTypeOllamaSubscriptionLocalRelay  = "RT-OLLAMA-SUBSCRIPTION-LOCAL-RELAY"
	RouteTypeGeminiAPIGenerateContent      = "RT-GEMINI-API-GENERATE-CONTENT"
)

// RouteTypeDescriptor is an extensible route registry entry. Registration
// describes a route contract; it does not prove provider capability or auth.
type RouteTypeDescriptor struct {
	ID                     string
	Name                   string
	VendorID               string
	Transport              string
	CredentialClass        string
	IntendedBillingClass   string
	AllowedModes           []seam.ExecutionMode
	Settings               SettingsKind
	SettingsVersion        int
	ValidateCustomSettings func(json.RawMessage) error
}

func (d RouteTypeDescriptor) Allows(mode seam.ExecutionMode) bool {
	for _, allowed := range d.AllowedModes {
		if allowed == mode {
			return true
		}
	}
	return false
}

func (d RouteTypeDescriptor) ValidateSettings(raw json.RawMessage) error {
	version := d.SettingsVersion
	if version == 0 {
		version = SchemaVersion
	}
	switch d.Settings {
	case SettingsHTTP:
		if d.ID == RouteTypeOpenAISubscriptionResponses {
			return validateSubscriptionResponsesSettings(raw)
		}
		return validateHTTPSettings(raw, version)
	case SettingsProcess:
		return validateProcessSettings(raw, version)
	case SettingsCustom:
		if d.ValidateCustomSettings == nil {
			return fmt.Errorf("custom settings validator is not registered")
		}
		return d.ValidateCustomSettings(raw)
	default:
		return fmt.Errorf("unsupported settings schema %q", d.Settings)
	}
}

// Registry owns route descriptors for one validation operation. Value copies
// share the descriptor map and must not be mutated concurrently; use Clone
// before extending a registry that is already in use.
type Registry struct {
	descriptors map[string]RouteTypeDescriptor
}

// NewRegistry contains the seven ADR routes plus explicitly registered extensions.
func NewRegistry() Registry { return registryWithMandatoryRoutes() }

func DefaultRegistry() Registry { return NewRegistry() }

func (r Registry) Clone() Registry {
	clone := NewEmptyRegistry()
	for id, descriptor := range r.descriptors {
		descriptor.AllowedModes = append([]seam.ExecutionMode(nil), descriptor.AllowedModes...)
		clone.descriptors[id] = descriptor
	}
	return clone
}

// NewEmptyRegistry is useful to a root join that is assembling an extensible
// catalog. Unknown route descriptors are retained only as disabled holds.
func NewEmptyRegistry() Registry { return Registry{descriptors: make(map[string]RouteTypeDescriptor)} }

func (r *Registry) Register(d RouteTypeDescriptor) error {
	if r == nil {
		return fmt.Errorf("nil route registry")
	}
	if r.descriptors == nil {
		r.descriptors = make(map[string]RouteTypeDescriptor)
	}
	if err := validateDescriptor(d); err != nil {
		return err
	}
	if _, exists := r.descriptors[d.ID]; exists {
		return fmt.Errorf("route descriptor %q already registered", d.ID)
	}
	d.AllowedModes = append([]seam.ExecutionMode(nil), d.AllowedModes...)
	r.descriptors[d.ID] = d
	return nil
}

func (r Registry) Lookup(id string) (RouteTypeDescriptor, bool) {
	d, ok := r.descriptors[id]
	if !ok {
		return RouteTypeDescriptor{}, false
	}
	d.AllowedModes = append([]seam.ExecutionMode(nil), d.AllowedModes...)
	return d, true
}

func (r Registry) IDs() []string {
	ids := make([]string, 0, len(r.descriptors))
	for id := range r.descriptors {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func validateDescriptor(d RouteTypeDescriptor) error {
	if err := boundedID(d.ID, "route descriptor id"); err != nil {
		return err
	}
	if err := boundedText(d.Name, "route descriptor name", 256); err != nil {
		return err
	}
	if err := boundedID(d.VendorID, "route descriptor vendor id"); err != nil {
		return err
	}
	if err := boundedText(d.Transport, "route descriptor transport", 128); err != nil {
		return err
	}
	if err := boundedText(d.CredentialClass, "route descriptor credential class", 128); err != nil {
		return err
	}
	if !validBillingClass(d.IntendedBillingClass) {
		return fmt.Errorf("route descriptor %q has invalid intended billing class %q", d.ID, d.IntendedBillingClass)
	}
	if len(d.AllowedModes) == 0 {
		return fmt.Errorf("route descriptor %q has no allowed modes", d.ID)
	}
	seen := make(map[seam.ExecutionMode]struct{}, len(d.AllowedModes))
	for _, mode := range d.AllowedModes {
		if !mode.Valid() {
			return fmt.Errorf("route descriptor %q has invalid mode %q", d.ID, mode)
		}
		if _, duplicate := seen[mode]; duplicate {
			return fmt.Errorf("route descriptor %q repeats mode %q", d.ID, mode)
		}
		seen[mode] = struct{}{}
	}
	if d.SettingsVersion < 0 || d.SettingsVersion > 32 {
		return fmt.Errorf("route descriptor %q has invalid settings version", d.ID)
	}
	if d.Settings == SettingsCustom && d.ValidateCustomSettings == nil {
		return fmt.Errorf("route descriptor %q has no custom settings validator", d.ID)
	}
	return nil
}

func registryWithMandatoryRoutes() Registry {
	r := NewEmptyRegistry()
	// Catalog owns vendor, modes, transport, auth class and billing class.
	// This package adds strict settings schemas instead of copying those rules.
	for _, id := range []string{RouteTypeAnthropicSubscriptionMessages, RouteTypeAnthropicAPIMessages,
		RouteTypeAnthropicSubscriptionCLI, RouteTypeOpenAIAPIHTTP,
		RouteTypeOpenAISubscriptionAppServer, RouteTypeOpenAISubscriptionResponses, RouteTypeOllamaLocalProxy, RouteTypeOllamaSubscriptionCloudHTTP, RouteTypeOllamaSubscriptionLocalRelay, RouteTypeGeminiAPIGenerateContent, RouteTypeOpenAICompatHTTP} {
		row, err := catalog.RouteTypeByID(id)
		if err != nil {
			panic(err)
		}
		settings := SettingsHTTP
		if id == RouteTypeAnthropicSubscriptionCLI || id == RouteTypeOpenAISubscriptionAppServer {
			settings = SettingsProcess
		}
		if id == RouteTypeOpenAICompatHTTP {
			settings = SettingsCustom
		}
		descriptor := RouteTypeDescriptor{ID: row.RouteTypeID, Name: row.RouteType, VendorID: row.VendorID,
			Transport: row.Transport, CredentialClass: row.CredentialClass, IntendedBillingClass: row.IntendedBillingLane,
			AllowedModes: row.AllowedModes, Settings: settings, SettingsVersion: SchemaVersion}
		if id == RouteTypeOpenAICompatHTTP {
			descriptor.ValidateCustomSettings = validateCompatSettings
		}
		if err := r.Register(descriptor); err != nil {
			panic(err)
		}
	}
	return r
}
