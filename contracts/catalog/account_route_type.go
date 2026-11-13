package catalog

// Account and route-type loaders over the other two embedded catalogs. Split
// from embed.go only to keep both files under the 300-line house limit; the
// embeds themselves live in embed.go.

import (
	"encoding/json"
	"fmt"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Account is one row of the provider-account catalog. It is a clean-room
// account coordinate: no vendor secret, no raw account token, and no
// credential value (identity-coordinates.v1.md:37).
type Account struct {
	AccountID      string
	SelectionOrder SelectionOrder
	// OperatorLabel is the human label the project lead selected the account by.
	OperatorLabel          string
	VendorID               string
	SelectedRouteTypeID    string
	SelectedModelBindingID string
	// CredentialReferenceID is a reference only; resolution belongs to
	// CredentialReferenceAuthority.
	CredentialReferenceID seam.CredentialReferenceID
	BillingLaneID         string
	// IntendedLane is the billing lane recorded before dispatch.
	IntendedLane string
	// ObservedBillingClassification stays "unknown" until a real receipt
	// proves otherwise. Intent is not proof.
	ObservedBillingClassification string
	// RequiredMode is the execution mode this account's selected route
	// requires.
	RequiredMode seam.ExecutionMode
	Status       string
	Holds        []string
	Owner        string
}

// RouteType is one row of the provider-route-type catalog.
type RouteType struct {
	RouteTypeID string
	// RouteType is the dotted route class, e.g. anthropic.subscription.messages.
	RouteType string
	VendorID  string
	// Transport is the route's transport class, e.g. direct-http or
	// codex-app-server-stdio-jsonl.
	Transport string
	// EndpointShape is the route's endpoint contract, e.g. "POST /v1/messages"
	// or "codex app-server".
	EndpointShape       string
	CredentialClass     string
	IntendedBillingLane string
	// AllowedModes is the exact mode set this route permits. A route with one
	// allowed mode may not be dispatched in the other
	// (wire-contract.v1.md:213).
	AllowedModes     []seam.ExecutionMode
	SelectionStatus  string
	CapabilityStatus string
	Owner            string
}

// Allows reports whether the route type permits the execution mode.
func (r RouteType) Allows(mode seam.ExecutionMode) bool {
	for _, m := range r.AllowedModes {
		if m == mode {
			return true
		}
	}
	return false
}

type accountCatalogDoc struct {
	SchemaVersion string       `json:"schema_version"`
	Accounts      []accountRow `json:"accounts"`
}

type accountRow struct {
	AccountID              string `json:"account_id"`
	SelectionOrder         string `json:"selection_order"`
	OperatorLabel          string `json:"operator_label"`
	VendorID               string `json:"vendor_id"`
	SelectedRouteTypeID    string `json:"selected_route_type_id"`
	SelectedModelBindingID string `json:"selected_model_binding_id"`
	CredentialReferenceID  string `json:"credential_reference_id"`
	BillingLaneID          string `json:"billing_lane_id"`
	BillingIntent          struct {
		IntendedLane string `json:"intended_lane"`
	} `json:"billing_intent"`
	ObservedBilling struct {
		Classification string `json:"classification"`
	} `json:"observed_billing"`
	Mode struct {
		Required string `json:"required"`
	} `json:"mode"`
	Status string   `json:"status"`
	Holds  []string `json:"holds"`
	Owner  string   `json:"owner"`
}

type routeTypeCatalogDoc struct {
	SchemaVersion string         `json:"schema_version"`
	RouteTypes    []routeTypeRow `json:"route_types"`
}

type routeTypeRow struct {
	RouteTypeID         string   `json:"route_type_id"`
	RouteType           string   `json:"route_type"`
	VendorID            string   `json:"vendor_id"`
	Transport           string   `json:"transport"`
	EndpointShape       string   `json:"endpoint_shape"`
	CredentialClass     string   `json:"credential_class"`
	IntendedBillingLane string   `json:"intended_billing_lane"`
	AllowedModes        []string `json:"allowed_modes"`
	SelectionStatus     string   `json:"selection_status"`
	CapabilityStatus    string   `json:"capability_status"`
	Owner               string   `json:"owner"`
}

// Accounts returns every account in catalog order.
func Accounts() ([]Account, error) { return loadAccounts() }

var loadAccounts = sync.OnceValues(func() ([]Account, error) {
	var doc accountCatalogDoc
	if err := json.Unmarshal(accountCatalogJSON, &doc); err != nil {
		return nil, fmt.Errorf("catalog: decode provider-account-catalog.v1.json: %w", err)
	}
	out := make([]Account, 0, len(doc.Accounts))
	for _, a := range doc.Accounts {
		if a.AccountID == "" {
			return nil, fmt.Errorf("catalog: provider-account-catalog.v1.json has a row with no account_id")
		}
		mode := seam.ExecutionMode(a.Mode.Required)
		if !mode.Valid() {
			return nil, fmt.Errorf("catalog: account %s requires mode %q, which is neither ordinary nor native_agent", a.AccountID, a.Mode.Required)
		}
		out = append(out, Account{
			AccountID:                     a.AccountID,
			SelectionOrder:                SelectionOrder(a.SelectionOrder),
			OperatorLabel:                 a.OperatorLabel,
			VendorID:                      a.VendorID,
			SelectedRouteTypeID:           a.SelectedRouteTypeID,
			SelectedModelBindingID:        a.SelectedModelBindingID,
			CredentialReferenceID:         seam.CredentialReferenceID(a.CredentialReferenceID),
			BillingLaneID:                 a.BillingLaneID,
			IntendedLane:                  a.BillingIntent.IntendedLane,
			ObservedBillingClassification: a.ObservedBilling.Classification,
			RequiredMode:                  mode,
			Status:                        a.Status,
			Holds:                         a.Holds,
			Owner:                         a.Owner,
		})
	}
	return out, nil
})

// AccountByID returns one account. An unresolved ID is a caller-typed failure,
// not a reason to pick another account.
func AccountByID(id string) (Account, error) {
	rows, err := Accounts()
	if err != nil {
		return Account{}, err
	}
	for _, a := range rows {
		if a.AccountID == id {
			return a, nil
		}
	}
	return Account{}, fmt.Errorf("catalog: no account %q in provider-account-catalog.v1.json", id)
}

// RouteTypes returns every route type in catalog order, including the
// mandatory-pending rows Q01 still owns.
func RouteTypes() ([]RouteType, error) { return loadRouteTypes() }

var loadRouteTypes = sync.OnceValues(func() ([]RouteType, error) {
	var doc routeTypeCatalogDoc
	if err := json.Unmarshal(routeTypeCatalogJSON, &doc); err != nil {
		return nil, fmt.Errorf("catalog: decode provider-route-type-catalog.v1.json: %w", err)
	}
	out := make([]RouteType, 0, len(doc.RouteTypes))
	for _, r := range doc.RouteTypes {
		if r.RouteTypeID == "" {
			return nil, fmt.Errorf("catalog: provider-route-type-catalog.v1.json has a row with no route_type_id")
		}
		modes := make([]seam.ExecutionMode, 0, len(r.AllowedModes))
		for _, m := range r.AllowedModes {
			mode := seam.ExecutionMode(m)
			if !mode.Valid() {
				return nil, fmt.Errorf("catalog: route type %s allows mode %q, which is neither ordinary nor native_agent", r.RouteTypeID, m)
			}
			modes = append(modes, mode)
		}
		out = append(out, RouteType{
			RouteTypeID:         r.RouteTypeID,
			RouteType:           r.RouteType,
			VendorID:            r.VendorID,
			Transport:           r.Transport,
			EndpointShape:       r.EndpointShape,
			CredentialClass:     r.CredentialClass,
			IntendedBillingLane: r.IntendedBillingLane,
			AllowedModes:        modes,
			SelectionStatus:     r.SelectionStatus,
			CapabilityStatus:    r.CapabilityStatus,
			Owner:               r.Owner,
		})
	}
	return out, nil
})

// RouteTypeByID returns one route type by ID.
func RouteTypeByID(id string) (RouteType, error) {
	rows, err := RouteTypes()
	if err != nil {
		return RouteType{}, err
	}
	for _, r := range rows {
		if r.RouteTypeID == id {
			return r, nil
		}
	}
	return RouteType{}, fmt.Errorf("catalog: no route type %q in provider-route-type-catalog.v1.json", id)
}
