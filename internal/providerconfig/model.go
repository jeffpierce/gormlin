// Package providerconfig defines the non-secret provider configuration domain.
//
// This package contains operator intent only. It does not resolve credentials,
// read environment variables, probe providers, or publish runtime generations.
package providerconfig

import (
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const SchemaVersion = 1

const maxDesiredBytes = 1024 * 1024

const (
	BillingSubscription = "subscription"
	BillingMeteredAPI   = "metered-api"
	BillingLocal        = "local"
)

// Desired is the normalized, non-secret provider configuration snapshot.
type Desired struct {
	SchemaVersion int                   `json:"schema_version"`
	Vendors       []Vendor              `json:"vendors"`
	Accounts      []Account             `json:"accounts"`
	BillingLanes  []BillingLane         `json:"billing_lanes"`
	Credentials   []CredentialReference `json:"credential_references"`
	Routes        []Route               `json:"routes"`
	Bindings      []Binding             `json:"bindings"`
	Defaults      Defaults              `json:"defaults"`
	DisplayOrder  []string              `json:"display_order"`
	Fallbacks     []FallbackPolicy      `json:"fallback_policies"`
}

type Vendor struct {
	ID      string `json:"vendor_id"`
	Label   string `json:"label"`
	Enabled bool   `json:"enabled"`
}

type Account struct {
	ID       string `json:"account_id"`
	VendorID string `json:"vendor_id"`
	Label    string `json:"label"`
	Purpose  string `json:"purpose"`
	Enabled  bool   `json:"enabled"`
	// Shortname is the operator's own short prefix for this account, used where a
	// model choice must say WHICH account it belongs to — Jeff's 2026-09-21 15:38
	// ruling: "the user should be able to give their accounts a shortname that
	// prefixes a model choice in the chat panel." It is presentation identity, not
	// payer meaning: it mints no billing lane, selects no credential, and naming
	// two accounts alike is refused rather than silently merged.
	//
	// Empty is the normal state, not a missing value: the effective shortname is
	// then DERIVED from the account's own vendor and route kind by
	// AccountShortnames, so nobody has to type one and no account is nameless.
	Shortname string `json:"shortname,omitempty"`
	// FullInputWindow opts this account into a model's full documented input
	// window past its long-context price tier — Jeff's 2026-10-21 14:25 ruling:
	// by default Gormlin compacts UNDER that tier so a conversation is never
	// billed at the long-context rate unasked. Only an OpenAI account may set
	// it (account_full_input_window.go); it selects no route or credential.
	FullInputWindow bool `json:"full_input_window,omitempty"`
	// ImageGeneration opts this account into OpenAI's hosted image generation
	// tool — Jeff's 2026-10-21 ruling "B": off by default, because generated
	// images bill separately. Only an OpenAI account may set it
	// (account_image_generation.go); it selects no route or credential.
	ImageGeneration bool `json:"image_generation,omitempty"`
	// OllamaPlanCredit is an operator-selected monthly allowance estimate.
	PlanCreditPlan         string `json:"plan_credit_plan,omitempty"`
	PlanCreditBillingDay   *int   `json:"plan_credit_billing_day,omitempty"`
	PlanCreditCustomAmount string `json:"plan_credit_custom_amount,omitempty"`
}

type BillingLane struct {
	ID            string `json:"billing_lane_id"`
	Label         string `json:"label"`
	IntendedClass string `json:"intended_class"`
}

type CredentialReference struct {
	ID        string          `json:"credential_reference_id"`
	AccountID string          `json:"account_id"`
	SourceID  string          `json:"source_id"`
	Enabled   bool            `json:"enabled"`
	Uses      []CredentialUse `json:"uses"`
}

type CredentialUse struct {
	RouteID                 string               `json:"route_instance_id"`
	Modes                   []seam.ExecutionMode `json:"execution_modes"`
	ExpectedCredentialClass string               `json:"expected_credential_class"`
}

type Route struct {
	ID            string               `json:"route_instance_id"`
	AccountID     string               `json:"account_id"`
	TypeID        string               `json:"route_type_id"`
	CredentialID  string               `json:"credential_reference_id"`
	BillingLaneID string               `json:"billing_lane_id,omitempty"`
	Modes         []seam.ExecutionMode `json:"execution_modes,omitempty"`
	Label         string               `json:"label"`
	Enabled       bool                 `json:"enabled"`
	Settings      json.RawMessage      `json:"settings"`
}

type Binding struct {
	ID            string             `json:"model_binding_id"`
	RouteID       string             `json:"route_instance_id"`
	VendorModelID string             `json:"vendor_model_id"`
	Mode          seam.ExecutionMode `json:"execution_mode"`
	BillingLaneID string             `json:"billing_lane_id"`
	Label         string             `json:"label"`
	Enabled       bool               `json:"enabled"`
}

type Selection struct {
	BindingID string             `json:"model_binding_id"`
	Mode      seam.ExecutionMode `json:"execution_mode"`
}

type Defaults struct {
	Conversation *Selection `json:"conversation,omitempty"`
}

type FallbackPolicy struct {
	ID      string         `json:"fallback_policy_id"`
	From    Selection      `json:"from"`
	Ordered []FallbackStep `json:"ordered"`
}

type FallbackStep struct {
	ID            string    `json:"step_id"`
	Target        Selection `json:"target"`
	SpendPolicyID string    `json:"spend_policy_id"`
}

// Decode parses a desired snapshot with unknown top-level and nested fields
// rejected. Route settings remain raw until Validate applies their registered
// descriptor schema; this keeps descriptor registration extensible without
// weakening the outer JSON boundary.
func Decode(raw []byte) (Desired, error) {
	if len(raw) == 0 {
		return Desired{}, fmt.Errorf("provider configuration is empty")
	}
	if len(raw) > maxDesiredBytes {
		return Desired{}, fmt.Errorf("provider configuration exceeds %d bytes", maxDesiredBytes)
	}
	var desired Desired
	if err := strictDecode(raw, &desired); err != nil {
		return Desired{}, fmt.Errorf("provider configuration: %w", err)
	}
	return desired, nil
}

// DeepCopy returns an independent desired snapshot. Settings and every nested
// slice are copied so an accepted operation cannot observe later edits.
func (d Desired) DeepCopy() Desired {
	out := d
	out.Vendors = append([]Vendor(nil), d.Vendors...)
	out.Accounts = append([]Account(nil), d.Accounts...)
	out.BillingLanes = append([]BillingLane(nil), d.BillingLanes...)
	out.Credentials = make([]CredentialReference, len(d.Credentials))
	for i := range d.Credentials {
		out.Credentials[i] = d.Credentials[i]
		out.Credentials[i].Uses = append([]CredentialUse(nil), d.Credentials[i].Uses...)
		for j := range out.Credentials[i].Uses {
			out.Credentials[i].Uses[j].Modes = append([]seam.ExecutionMode(nil), d.Credentials[i].Uses[j].Modes...)
		}
	}
	out.Routes = make([]Route, len(d.Routes))
	for i := range d.Routes {
		out.Routes[i] = d.Routes[i]
		out.Routes[i].Settings = append(json.RawMessage(nil), d.Routes[i].Settings...)
		out.Routes[i].Modes = append([]seam.ExecutionMode(nil), d.Routes[i].Modes...)
	}
	out.Bindings = append([]Binding(nil), d.Bindings...)
	if d.Defaults.Conversation != nil {
		selection := *d.Defaults.Conversation
		out.Defaults.Conversation = &selection
	}
	out.DisplayOrder = append([]string(nil), d.DisplayOrder...)
	out.Fallbacks = make([]FallbackPolicy, len(d.Fallbacks))
	for i := range d.Fallbacks {
		out.Fallbacks[i] = d.Fallbacks[i]
		out.Fallbacks[i].Ordered = append([]FallbackStep(nil), d.Fallbacks[i].Ordered...)
	}
	return out
}

// Clone is a short compatibility spelling for callers that use clone-style
// snapshots.
func (d Desired) Clone() Desired { return d.DeepCopy() }
