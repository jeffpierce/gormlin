package seam

import "context"

const SchemaRequestTargetsRead = "gormlin.request-targets.read.v1"

// RequestTarget is a route/model coordinate. It carries no generated binding ID.
type RequestTarget struct {
	Scope         RequestLimitScope `json:"scope"`
	Label         string            `json:"label"`
	AccountLabel  string            `json:"account_label"`
	Model         string            `json:"model"`
	ExecutionMode ExecutionMode     `json:"execution_mode"`
	Observed      bool              `json:"current_observed"`
	// PricedPerToken is PricedPerToken for the target's vendor and class: a
	// money ceiling can be set on it.
	PricedPerToken bool `json:"priced_per_token"`
}

type RequestTargetsView struct {
	ConfigRevision uint64          `json:"config_revision"`
	Targets        []RequestTarget `json:"targets"`
	Completeness   string          `json:"completeness"`
	Reason         string          `json:"reason,omitempty"`
}

type RequestTargetsReader interface {
	ReadRequestTargets(context.Context) (RequestTargetsView, error)
}

type RequestTargetsProjector interface {
	ResolveRequestTargets(context.Context, ConfigView) RequestTargetsView
}
