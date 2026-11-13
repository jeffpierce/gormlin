package config

import (
	"fmt"

	"github.com/jeffpierce/gormlin/contracts/catalog"
)

// ModelSource records which layer supplied a resolved model id.
type ModelSource string

const (
	// ModelSourceConfig means the gormlin config file's operator override
	// for the binding was set and used.
	ModelSourceConfig ModelSource = "config"
	// ModelSourceCatalog means catalog.Bindings' operator-selected
	// vendor_model_id (provider-model-binding-catalog.v1.json) was used
	// because no config override was set.
	ModelSourceCatalog ModelSource = "catalog"
)

// ResolvedModel is one binding's resolved vendor model id plus the layer that
// supplied it, ready for the boot receipt line
// "binding=… model=… source=config|catalog".
type ResolvedModel struct {
	ModelID string
	Source  ModelSource
}

// ModelSelectionError reports that a binding has no model id after checking
// both the config override and the catalog. It names the binding and the
// config key an operator (or, later, onboarding) can set to resolve it.
type ModelSelectionError struct {
	Binding   catalog.SelectionOrder
	ConfigKey string
}

func (e *ModelSelectionError) Error() string {
	return fmt.Sprintf(
		"config: no model id for binding %q; set %s, or resolve the catalog's vendor_model_id",
		e.Binding, e.ConfigKey,
	)
}

// ResolveModel resolves the vendor model id to dispatch for binding, in this
// precedence:
//
//  1. operatorOverride — the binding's config-file value (empty string means
//     unset). This is the SAME field first-boot/onboarding will write later
//     (project lead, operator ruling 2026-09-16 16:20: "default models should be
//     chosen during first-boot/onboarding"); until onboarding exists, an
//     operator may set it by hand in the gormlin config file. See
//     configKeyFor for the exact key per binding, registered in
//     contracts/catalog/config-field-catalog.v1.json.
//  2. the catalog's operator-selected vendor_model_id — whatever
//     catalog.FirstBinding()/catalog.FastFollowBinding() already return from
//     contracts/catalog/provider-model-binding-catalog.v1.json. As of commit
//     6bc0e06 both Q06 bindings carry an explicit, non-null value here
//     (claude-sonnet-5, gpt-5.6-luna), so this layer is normally sufficient
//     on its own.
//  3. neither is set: a typed *ModelSelectionError naming the binding and its
//     config key. There is NO literal fallback model id baked into this
//     package — a missing selection is a boot-time error, never a guess.
func ResolveModel(binding catalog.SelectionOrder, operatorOverride string) (ResolvedModel, error) {
	key, err := configKeyFor(binding)
	if err != nil {
		return ResolvedModel{}, err
	}

	if operatorOverride != "" {
		return ResolvedModel{ModelID: operatorOverride, Source: ModelSourceConfig}, nil
	}

	b, err := catalogBinding(binding)
	if err != nil {
		return ResolvedModel{}, fmt.Errorf("config: resolve %s binding for model lookup: %w", binding, err)
	}
	if b.Coordinate.VendorModelID != "" {
		return ResolvedModel{ModelID: b.Coordinate.VendorModelID, Source: ModelSourceCatalog}, nil
	}

	return ResolvedModel{}, &ModelSelectionError{Binding: binding, ConfigKey: key}
}

// configKeyFor returns the gormlin config file key that carries the operator
// override for binding. Registered as FLD-MODEL-OVERRIDE-FIRST and
// FLD-MODEL-OVERRIDE-FASTFOLLOW in
// contracts/catalog/config-field-catalog.v1.json.
func configKeyFor(binding catalog.SelectionOrder) (string, error) {
	switch binding {
	case catalog.SelectionFirst:
		return "model_overrides.first_model_id", nil
	case catalog.SelectionFastFollow:
		return "model_overrides.fast_follow_model_id", nil
	default:
		return "", fmt.Errorf("config: unknown selection order %q", binding)
	}
}

// catalogBinding looks up the catalog's resolved binding for the given
// selection order, using the same lookups Defaults() already calls.
func catalogBinding(binding catalog.SelectionOrder) (catalog.ModelBinding, error) {
	switch binding {
	case catalog.SelectionFirst:
		return catalog.FirstBinding()
	case catalog.SelectionFastFollow:
		return catalog.FastFollowBinding()
	default:
		return catalog.ModelBinding{}, fmt.Errorf("config: unknown selection order %q", binding)
	}
}
