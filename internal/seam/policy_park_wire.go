package seam

// Wire envelopes for the policy park routes. Page and receipt payloads are the
// PolicyParkPage and PolicyParkRulingReceipt types in policy_park.go and
// policy_ruling.go.

const (
	SchemaPolicyParksRead = "gormlin.policy_parks.read.v1"
	SchemaPolicyParkRule  = "gormlin.policy_park.rule.v1"
)

// PolicyParksReadRequest is the gormlin.policy_parks.read.v1 query.
type PolicyParksReadRequest struct {
	SchemaVersion string   `json:"schema_version"`
	After         OpaqueID `json:"after,omitempty"`
	Limit         int      `json:"limit,omitempty"`
}

// PolicyParkRaiseLimits is the limit a raise ruling asks the configuration to take.
// A raise may include any combination of the held RequestLimit, TimeLimit and MoneyLimit rules.
type PolicyParkRaiseLimits struct {
	RequestLimit *RequestLimitRule `json:"request_limit,omitempty"`
	TimeLimit    *TimeLimitRule    `json:"time_limit,omitempty"`
	MoneyLimit   *MoneyLimitRule   `json:"money_limit,omitempty"`
}

// PolicyParkRuleRequest is the gormlin.policy_park.rule.v1 command.
type PolicyParkRuleRequest struct {
	SchemaVersion          string                 `json:"schema_version"`
	CommandID              OpaqueID               `json:"command_id"`
	ParkID                 OpaqueID               `json:"park_id"`
	Action                 PolicyParkAction       `json:"action"`
	Raise                  *PolicyParkRaiseLimits `json:"raise,omitempty"`
	ObservedConfigRevision uint64                 `json:"observed_config_revision,omitempty"`
}

// PolicyParksReadReply answers a policy park read.
type PolicyParksReadReply struct {
	SchemaVersion string         `json:"schema_version"`
	Page          PolicyParkPage `json:"page"`
}

// PolicyParkRuleReply answers a policy park ruling.
type PolicyParkRuleReply struct {
	SchemaVersion string                  `json:"schema_version"`
	CommandID     OpaqueID                `json:"command_id"`
	Receipt       PolicyParkRulingReceipt `json:"receipt"`
}
