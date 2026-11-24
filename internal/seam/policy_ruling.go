package seam

import (
	"context"
	"time"
)

type PolicyParkAction string

const (
	PolicyParkSendOnce PolicyParkAction = "send_once"
	PolicyParkRaise    PolicyParkAction = "raise"
	PolicyParkCancel   PolicyParkAction = "cancel"
)

// OnlyCeilingRules reports whether the patch edits at least one ceiling and no other settings.
func (p ConfigPatch) OnlyCeilingRules() bool {
	hasCeiling := p.RequestLimit != nil || p.TimeLimit != nil || p.MoneyLimit != nil
	p.RequestLimit, p.TimeLimit, p.MoneyLimit = nil, nil, nil
	return hasCeiling && p == (ConfigPatch{})
}

// Endpoint is stamped by the host. Raise edits one or more held ceiling rules
// for this park through the configuration authority. Observed revisions are provenance.
type PolicyParkRulingCommand struct {
	CatalogActionOwner
	ParkID                 OpaqueID         `json:"park_id"`
	Action                 PolicyParkAction `json:"action"`
	Raise                  *ConfigPatch     `json:"raise,omitempty"`
	ObservedConfigRevision uint64           `json:"observed_config_revision,omitempty"`
}

type PolicyParkRulingReceipt struct {
	CommandID           OpaqueID            `json:"command_id"`
	ParkID              OpaqueID            `json:"park_id"`
	OperationID         OpaqueID            `json:"operation_id"`
	Action              PolicyParkAction    `json:"action"`
	State               string              `json:"state"`
	TerminalOutcome     string              `json:"terminal_outcome,omitempty"`
	ConfigCommandID     OpaqueID            `json:"config_command_id,omitempty"`
	ConfigReceipt       *ConfigApplyReceipt `json:"config_receipt,omitempty"`
	AuthorizedAttemptID OpaqueID            `json:"authorized_attempt_id,omitempty"`
	ReplacementParkID   OpaqueID            `json:"replacement_park_id,omitempty"`
	Cause               string              `json:"cause,omitempty"`
	CreatedAt           time.Time           `json:"created_at"`
	UpdatedAt           time.Time           `json:"updated_at"`
}

type PolicyParkResume struct {
	ParkID          OpaqueID `json:"park_id"`
	RulingCommandID OpaqueID `json:"ruling_command_id"`
}

// PolicyRuleOverride changes only the explicitly edited accepted rule. The
// applied settings receipt remains its source; unrelated accepted rules stay.
type PolicyRuleOverride struct {
	RulingCommandID OpaqueID          `json:"ruling_command_id"`
	ConfigCommandID OpaqueID          `json:"config_command_id"`
	ConfigRevision  ConfigRevision    `json:"config_revision"`
	CountRule       *RequestLimitRule `json:"count_rule,omitempty"`
	TimeRule        *TimeLimitRule    `json:"time_rule,omitempty"`
	MoneyRule       *MoneyLimitRule   `json:"money_rule,omitempty"`
}

// PolicyAdmissionAuthorization is immutable evidence on the NEW attempt. It
// never rewrites the denied attempt, measured totals, or original acceptance.
type PolicyAdmissionAuthorization struct {
	SourceParkID    OpaqueID                    `json:"source_park_id,omitempty"`
	RulingCommandID OpaqueID                    `json:"ruling_command_id,omitempty"`
	Action          PolicyParkAction            `json:"action,omitempty"`
	BoundaryDigest  string                      `json:"boundary_digest,omitempty"`
	ConsumesGrant   bool                        `json:"consumes_grant"`
	SendOnce        bool                        `json:"send_once"`
	Overrides       []PolicyRuleOverride        `json:"overrides,omitempty"`
	Provider        *PolicyProviderContinuation `json:"provider,omitempty"`
}

type PolicyParkRulingAuthority interface {
	RulePolicyPark(context.Context, PolicyParkRulingCommand) (PolicyParkRulingReceipt, error)
}
