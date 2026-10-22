package config

import (
	"fmt"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
)

// ProviderState is the normalized provider intent plus authority-owned route
// generations. It is a prepared configuration view only: it does not enroll
// credentials, call a provider, or publish runtime activation.
//
// Desired is authoritative. Its Bindings are the normalized binding entities
// used to generate the legacy Config.Bindings compatibility projection; that
// projection is never an independent edit surface.
type ProviderState struct {
	Desired          providerconfig.Desired `json:"desired"`
	RouteGenerations map[string]int         `json:"route_generations"`
}

// BuildProviderState validates and deep-copies normalized desired state and
// route generations, then prepares the catalog binding projection.
func BuildProviderState(desired providerconfig.Desired, generations map[string]int, registry providerconfig.Registry) (ProviderState, error) {
	state, _, err := compileProviderState(desired, generations, registry)
	return state, err
}

func compileProviderState(desired providerconfig.Desired, generations map[string]int, registry providerconfig.Registry) (ProviderState, ProviderProjection, error) {
	if len(registry.IDs()) == 0 {
		return ProviderState{}, ProviderProjection{}, fmt.Errorf("provider state: route registry is unavailable")
	}
	desired = desired.DeepCopy()
	projection, err := CompileProviderProjectionWithRegistry(desired, generations, registry)
	if err != nil {
		return ProviderState{}, ProviderProjection{}, err
	}
	if projection.Bindings == nil {
		projection.Bindings = []catalog.ModelBinding{}
	}
	return ProviderState{Desired: desired, RouteGenerations: cloneRouteGenerations(generations)}, projection, nil
}

// ValidateProviderState validates an existing state and rebuilds its
// compatibility projection. The returned state is independent of the input.
func ValidateProviderState(state ProviderState, registry providerconfig.Registry) (ProviderState, []catalog.ModelBinding, error) {
	validated, projection, err := compileProviderState(state.Desired, state.RouteGenerations, registry)
	if err != nil {
		return ProviderState{}, nil, err
	}
	return validated, append([]catalog.ModelBinding(nil), projection.Bindings...), nil
}

func (s ProviderState) DeepCopy() ProviderState {
	s.Desired = s.Desired.DeepCopy()
	s.RouteGenerations = cloneRouteGenerations(s.RouteGenerations)
	return s
}

func cloneRouteGenerations(values map[string]int) map[string]int {
	if values == nil {
		return nil
	}
	copyOfValues := make(map[string]int, len(values))
	for key, value := range values {
		copyOfValues[key] = value
	}
	return copyOfValues
}

func providerProjection(c Config) (ProviderState, ProviderProjection, error) {
	if c.Providers == nil {
		return ProviderState{}, ProviderProjection{}, fmt.Errorf("provider state is absent")
	}
	input := c.Providers.DeepCopy()
	return compileProviderState(input.Desired, input.RouteGenerations, providerconfig.DefaultRegistry())
}

func normalizeProviderState(c Config) (Config, error) {
	if c.Providers == nil {
		return c, nil
	}
	state, projection, err := providerProjection(c)
	if err != nil {
		return Config{}, err
	}
	c.Providers = &state
	c.Bindings = append([]catalog.ModelBinding(nil), projection.Bindings...)
	return c, nil
}

// NormalizeProviderState validates and rebuilds the generated legacy binding
// projection for a configuration carrying Providers. Legacy configurations
// are returned through unchanged clone semantics.
func NormalizeProviderState(c Config, registry providerconfig.Registry) (Config, error) {
	if c.Providers == nil {
		return cloneConfig(c), nil
	}
	state, bindings, err := ValidateProviderState(c.Providers.DeepCopy(), registry)
	if err != nil {
		return Config{}, err
	}
	c = cloneConfig(c)
	c.Providers = &state
	c.Bindings = bindings
	return c, nil
}

func configForStorage(c Config) (Config, error) {
	c = cloneConfig(c)
	if c.Providers != nil {
		if _, err := normalizeCurrentInstallations(&c); err != nil {
			return Config{}, err
		}
		state, bindings, err := ValidateProviderState(c.Providers.DeepCopy(), providerconfig.DefaultRegistry())
		if err != nil {
			return Config{}, err
		}
		c.Providers = &state
		c.Bindings = bindings
		// ProviderState.Desired is authoritative. The top-level legacy bindings
		// are a duplicate compatibility projection and are omitted on disk.
		c.Bindings = nil
	}
	return c, nil
}
