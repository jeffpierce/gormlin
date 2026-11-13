// Package catalog embeds the frozen provider catalogs (accounts, route types,
// route instances, model bindings) and exposes typed loaders over them. The
// embedded JSON is the single source of truth: no account, route, generation,
// vendor model, or execution mode from those files is copied into a Go
// constant here, so editing a catalog changes the product.
//
// The two first-capability bindings are PMB-Q06-FIRST-ANTHROPIC-001 (first, ordinary) and
// PMB-Q06-FASTFOLLOW-OPENAI-001 (fast-follow, native_agent). Their vendor models
// are read from provider-model-binding-catalog.v1.json.
//
// A binding whose vendor_model_id is null loads with ModelSelectionHold set,
// never with a substituted default. internal/config/models.go layers a
// config-file-writable operator override on top of whatever this package
// returns.
package catalog

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

//go:embed provider-model-binding-catalog.v1.json
var modelBindingCatalogJSON []byte

//go:embed provider-account-catalog.v1.json
var accountCatalogJSON []byte

//go:embed provider-route-instance-catalog.v1.json
var routeInstanceCatalogJSON []byte

//go:embed provider-route-type-catalog.v1.json
var routeTypeCatalogJSON []byte

// SelectionOrder is the operator's selection order for a binding, account, or
// route instance.
type SelectionOrder string

const (
	// SelectionFirst is the first capability: the Anthropic subscription
	// messages route.
	SelectionFirst SelectionOrder = "first"
	// SelectionFastFollow is the fast-follow capability: the Codex app-server
	// route.
	SelectionFastFollow SelectionOrder = "fast-follow"
)

// ModelBinding is one resolved row of the provider-model-binding catalog,
// joined with its route instance for route_generation.
type ModelBinding struct {
	// Coordinate is the exact dispatch coordinate, ready to place in a
	// command, an accepted event, and a receipt.
	Coordinate seam.BindingCoordinate
	// SelectionOrder is "first" or "fast-follow".
	SelectionOrder SelectionOrder
	// ModelSelectionHold is true when the catalog's vendor_model_id is null.
	// Coordinate.VendorModelID is then empty and the command must return
	// ERR-MODEL-SELECTION-HOLD before transport; it must NOT fall back to a
	// configured or first-available model.
	ModelSelectionHold bool
	// VendorModelStatus is the catalog's own status for the model choice, e.g.
	// "operator-selected".
	VendorModelStatus string
	// Status is the catalog's row status, e.g.
	// "selected-binding-model-resolved" or "selected-binding-auth-hold". A
	// non-resolved status is an open hold owned elsewhere, not permission to
	// dispatch anyway.
	Status string
	// Owner is the row's named owner.
	Owner string
}

// RouteInstance is one row of the provider-route-instance catalog.
type RouteInstance struct {
	RouteInstanceID string
	// RouteGeneration is the generation coordinate receipts record. It
	// increments on replacement and never mutates in place.
	RouteGeneration int
	AccountID       string
	RouteTypeID     string
	ModelBindingID  string
	SelectionOrder  SelectionOrder
	Status          string
	Holds           []string
}

type modelBindingCatalogDoc struct {
	SchemaVersion string            `json:"schema_version"`
	Bindings      []modelBindingRow `json:"bindings"`
}

type modelBindingRow struct {
	ModelBindingID  string `json:"model_binding_id"`
	SelectionOrder  string `json:"selection_order"`
	AccountID       string `json:"account_id"`
	RouteInstanceID string `json:"route_instance_id"`
	RouteTypeID     string `json:"route_type_id"`
	// VendorModelID is a pointer so an explicit JSON null is distinguishable
	// from an empty string; both mean hold.
	VendorModelID     *string `json:"vendor_model_id"`
	VendorModelStatus string  `json:"vendor_model_status"`
	ExecutionMode     string  `json:"execution_mode"`
	Status            string  `json:"status"`
	Owner             string  `json:"owner"`
}

type routeInstanceCatalogDoc struct {
	SchemaVersion  string             `json:"schema_version"`
	RouteInstances []routeInstanceRow `json:"route_instances"`
}

type routeInstanceRow struct {
	RouteInstanceID string   `json:"route_instance_id"`
	RouteGeneration int      `json:"route_generation"`
	SelectionOrder  string   `json:"selection_order"`
	AccountID       string   `json:"account_id"`
	RouteTypeID     string   `json:"route_type_id"`
	ModelBindingID  string   `json:"model_binding_id"`
	Status          string   `json:"status"`
	Holds           []string `json:"holds"`
}

// RouteInstances returns every route instance in catalog order.
func RouteInstances() ([]RouteInstance, error) { return loadRouteInstances() }

var loadRouteInstances = sync.OnceValues(func() ([]RouteInstance, error) {
	var doc routeInstanceCatalogDoc
	if err := json.Unmarshal(routeInstanceCatalogJSON, &doc); err != nil {
		return nil, fmt.Errorf("catalog: decode provider-route-instance-catalog.v1.json: %w", err)
	}
	out := make([]RouteInstance, 0, len(doc.RouteInstances))
	for _, r := range doc.RouteInstances {
		if r.RouteInstanceID == "" {
			return nil, fmt.Errorf("catalog: provider-route-instance-catalog.v1.json has a row with no route_instance_id")
		}
		if r.RouteGeneration < 1 {
			return nil, fmt.Errorf("catalog: route instance %s has route_generation %d; generations start at 1", r.RouteInstanceID, r.RouteGeneration)
		}
		out = append(out, RouteInstance{
			RouteInstanceID: r.RouteInstanceID,
			RouteGeneration: r.RouteGeneration,
			AccountID:       r.AccountID,
			RouteTypeID:     r.RouteTypeID,
			ModelBindingID:  r.ModelBindingID,
			SelectionOrder:  SelectionOrder(r.SelectionOrder),
			Status:          r.Status,
			Holds:           r.Holds,
		})
	}
	return out, nil
})

// RouteInstance returns one route instance by ID.
func RouteInstanceByID(id string) (RouteInstance, error) {
	rows, err := RouteInstances()
	if err != nil {
		return RouteInstance{}, err
	}
	for _, r := range rows {
		if r.RouteInstanceID == id {
			return r, nil
		}
	}
	return RouteInstance{}, fmt.Errorf("catalog: no route instance %q in provider-route-instance-catalog.v1.json", id)
}

// Bindings returns every model binding in catalog order, each joined with its
// route instance.
func Bindings() ([]ModelBinding, error) { return loadBindings() }

var loadBindings = sync.OnceValues(func() ([]ModelBinding, error) {
	var doc modelBindingCatalogDoc
	if err := json.Unmarshal(modelBindingCatalogJSON, &doc); err != nil {
		return nil, fmt.Errorf("catalog: decode provider-model-binding-catalog.v1.json: %w", err)
	}
	instances, err := RouteInstances()
	if err != nil {
		return nil, fmt.Errorf("catalog: model bindings need route instances: %w", err)
	}
	byID := make(map[string]RouteInstance, len(instances))
	for _, r := range instances {
		byID[r.RouteInstanceID] = r
	}

	out := make([]ModelBinding, 0, len(doc.Bindings))
	for _, row := range doc.Bindings {
		inst, ok := byID[row.RouteInstanceID]
		if !ok {
			return nil, fmt.Errorf("catalog: binding %s names route instance %q, which is not in provider-route-instance-catalog.v1.json", row.ModelBindingID, row.RouteInstanceID)
		}
		// The two catalogs cross-reference each other. A disagreement is
		// ERR-BINDING-AMBIGUOUS territory and must never be silently resolved
		// in favor of one file.
		if inst.RouteTypeID != row.RouteTypeID {
			return nil, fmt.Errorf("catalog: binding %s says route_type_id %q, route instance %s says %q", row.ModelBindingID, row.RouteTypeID, inst.RouteInstanceID, inst.RouteTypeID)
		}
		if inst.ModelBindingID != row.ModelBindingID {
			return nil, fmt.Errorf("catalog: route instance %s names binding %q, but binding %s claims it", inst.RouteInstanceID, inst.ModelBindingID, row.ModelBindingID)
		}
		if inst.AccountID != row.AccountID {
			return nil, fmt.Errorf("catalog: binding %s says account_id %q, route instance %s says %q", row.ModelBindingID, row.AccountID, inst.RouteInstanceID, inst.AccountID)
		}
		mode := seam.ExecutionMode(row.ExecutionMode)
		if !mode.Valid() {
			return nil, fmt.Errorf("catalog: binding %s has execution_mode %q, which is neither ordinary nor native_agent", row.ModelBindingID, row.ExecutionMode)
		}

		b := ModelBinding{
			Coordinate: seam.BindingCoordinate{
				ModelBindingID:  seam.OpaqueID(row.ModelBindingID),
				AccountID:       seam.OpaqueID(row.AccountID),
				RouteInstanceID: seam.OpaqueID(row.RouteInstanceID),
				RouteTypeID:     seam.OpaqueID(row.RouteTypeID),
				RouteGeneration: inst.RouteGeneration,
				ExecutionMode:   mode,
			},
			SelectionOrder:    SelectionOrder(row.SelectionOrder),
			VendorModelStatus: row.VendorModelStatus,
			Status:            row.Status,
			Owner:             row.Owner,
		}
		// A null or empty vendor_model_id is an explicit hold, never a
		// default. VendorModelID stays empty so no caller can mistake a
		// placeholder for a model. As of commit 6bc0e06 neither of those bindings
		// hits this branch (both have an explicit vendor_model_id), but the
		// check remains live for any future binding the catalog adds unresolved.
		if row.VendorModelID == nil || *row.VendorModelID == "" {
			b.ModelSelectionHold = true
		} else {
			b.Coordinate.VendorModelID = *row.VendorModelID
		}
		out = append(out, b)
	}
	return out, nil
})

// Binding returns one binding by model_binding_id. An unresolved ID is
// ERR-BINDING-MISSING for the caller to type.
func Binding(modelBindingID string) (ModelBinding, error) {
	rows, err := Bindings()
	if err != nil {
		return ModelBinding{}, err
	}
	for _, b := range rows {
		if string(b.Coordinate.ModelBindingID) == modelBindingID {
			return b, nil
		}
	}
	return ModelBinding{}, fmt.Errorf("catalog: no model binding %q in provider-model-binding-catalog.v1.json", modelBindingID)
}

// FirstBinding returns the binding the operator selected first. It is looked
// up by selection_order rather than by a hardcoded ID so the catalog stays the
// only place the selection is recorded.
func FirstBinding() (ModelBinding, error) { return bindingBySelection(SelectionFirst) }

// FastFollowBinding returns the fast-follow binding.
func FastFollowBinding() (ModelBinding, error) { return bindingBySelection(SelectionFastFollow) }

func bindingBySelection(order SelectionOrder) (ModelBinding, error) {
	rows, err := Bindings()
	if err != nil {
		return ModelBinding{}, err
	}
	var found []ModelBinding
	for _, b := range rows {
		if b.SelectionOrder == order {
			found = append(found, b)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return ModelBinding{}, fmt.Errorf("catalog: no binding with selection_order %q", order)
	default:
		return ModelBinding{}, fmt.Errorf("catalog: %d bindings claim selection_order %q; the selection is ambiguous", len(found), order)
	}
}
