package seam

import "time"

type RequestLimitScope struct {
	AccountID       string `json:"account_id"`
	RouteInstanceID string `json:"route_instance_id"`
	// ModelBindingID is retained for historical binding-scoped rules. New
	// route/model rules leave it empty and name VendorModelID plus mode.
	ModelBindingID string        `json:"model_binding_id,omitempty"`
	VendorModelID  string        `json:"vendor_model_id,omitempty"`
	ExecutionMode  ExecutionMode `json:"execution_mode,omitempty"`
	BillingLaneID  string        `json:"billing_lane_id"`
	IntendedClass  string        `json:"intended_class"`
}

type RequestLimitRule struct {
	PolicyID     string            `json:"policy_id"`
	Scope        RequestLimitScope `json:"scope"`
	Enabled      bool              `json:"enabled"`
	RequestLimit int64             `json:"request_limit"`
	WindowStart  time.Time         `json:"window_start"`
	WindowEnd    time.Time         `json:"window_end"`
	// Period makes the count start again each day, week or month inside the
	// window (CeilingPeriodAt); empty is one count over the whole window.
	Period         string `json:"period,omitempty"`
	InactiveReason string `json:"inactive_reason,omitempty"`
}

type RequestLimitBinding struct {
	Scope         RequestLimitScope `json:"scope"`
	Label         string            `json:"label"`
	AccountLabel  string            `json:"account_label"`
	Model         string            `json:"model"`
	ExecutionMode ExecutionMode     `json:"execution_mode"`
}
