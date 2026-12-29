package seam

import (
	"context"
	"fmt"
	"strings"
	"time"
)

type GoalBudgetKind string

const (
	GoalBudgetElapsed GoalBudgetKind = "elapsed_time"
	GoalBudgetTokens  GoalBudgetKind = "observed_tokens"
	GoalBudgetSpend   GoalBudgetKind = "spend"
)

type GoalBudgetBasis string

const GoalBudgetEstimatedAPICost GoalBudgetBasis = "estimated_api_cost"

// GoalBudgetActualBilledCost is the retired basis. The host cannot measure it
// (no provider billing evidence is composed), so a new goal or rubric may not
// choose it; goals that already hold it keep reading it, unavailable. It is
// untyped on purpose: the generated wire type lists only selectable bases.
const GoalBudgetActualBilledCost = "actual_billed_cost"

// GoalSelectableBases is the one definition of the budget bases a new goal or
// rubric may choose. The agent tool enum, goal and rubric validation and the
// wire type all derive from it.
var GoalSelectableBases = []GoalBudgetBasis{GoalBudgetEstimatedAPICost}

// GoalBasisSelectable reports whether a new budget may choose the basis.
func GoalBasisSelectable(basis GoalBudgetBasis) bool {
	for _, b := range GoalSelectableBases {
		if b == basis {
			return true
		}
	}
	return false
}

// GoalBasisRefusal words the refusal for a basis a new budget may not choose.
func GoalBasisRefusal(basis string) string {
	valid := make([]string, len(GoalSelectableBases))
	for i, b := range GoalSelectableBases {
		valid[i] = string(b)
	}
	return fmt.Sprintf("cost basis %q cannot be used: the host cannot measure it, so the budget would read no spend; use %s", basis, strings.Join(valid, " or "))
}

type GoalBudget struct {
	BudgetID OpaqueID        `json:"budget_id"`
	Kind     GoalBudgetKind  `json:"kind"`
	Limit    string          `json:"limit"`
	Unit     string          `json:"unit"`
	Basis    GoalBudgetBasis `json:"basis,omitempty"`
}

// GoalBudgetObservation is one budget measured at a turn boundary. A measured
// value is judged against the limit whatever its coverage: requests still
// running have no counters yet and are counted at a later boundary.
type GoalBudgetObservation struct {
	BudgetID      OpaqueID        `json:"budget_id"`
	Basis         GoalBudgetBasis `json:"basis,omitempty"`
	State         string          `json:"state"`
	ObservedValue *string         `json:"observed_value,omitempty"`
	Unit          string          `json:"unit"`
	Coverage      string          `json:"coverage"`
	ObservedAt    time.Time       `json:"observed_at"`
	Reason        string          `json:"reason,omitempty"`
	// UnpricedReasons says what a spend budget's value leaves out, as codes.
	UnpricedReasons []string `json:"unpriced_reasons,omitempty"`
	VendorIDs       []string `json:"vendor_ids,omitempty"`
	// Counts says in plain words what the measured value counts.
	Counts string `json:"counts,omitempty"`
	// LinkedRequests is how many provider requests the goal holds;
	// RequestsWithoutCounters is how many of them had no usage counters yet.
	LinkedRequests          int `json:"linked_requests,omitempty"`
	RequestsWithoutCounters int `json:"requests_without_counters,omitempty"`
	// CacheReadExcluded is the cache-read total a token budget leaves out.
	CacheReadExcluded *string `json:"cache_read_excluded,omitempty"`
	// Unmeasured says why no value was measured: GoalBudgetUsageUnreadable or
	// GoalBudgetNotMeasurable. It is empty when a value was measured.
	Unmeasured string `json:"unmeasured,omitempty"`
}

const (
	// GoalBudgetUsageUnreadable: the usage records could not be read at all.
	GoalBudgetUsageUnreadable = "usage_unreadable"
	// GoalBudgetNotMeasurable: the budget's basis or currency cannot be
	// measured by this host, so its limit could never stop the goal.
	GoalBudgetNotMeasurable = "not_measurable"
)

// GoalTokenBudgetCounts is what a token budget counts, in the words the
// operator and the agent see. Conversation re-read from cache is not counted.
const GoalTokenBudgetCounts = "tokens not read from cache (new input, cache writes and output)"

type GoalBlocker struct {
	Kind            string   `json:"kind"`
	Cause           string   `json:"cause"`
	MissingCoverage []string `json:"missing_coverage,omitempty"`
	// Needs says what the agent needs from the operator to get unblocked; the
	// agent goal tool requires it on block.
	Needs string `json:"needs,omitempty"`
}

type GoalAttribution struct {
	GoalID       OpaqueID `json:"goal_id"`
	GoalRevision uint64   `json:"goal_revision"`
	WorkRole     string   `json:"work_role"`
}

type GoalContinuationObservation struct {
	GoalID               OpaqueID                `json:"goal_id"`
	GoalRevision         uint64                  `json:"goal_revision"`
	BoundaryOperationID  OpaqueID                `json:"boundary_operation_id"`
	BoundaryCommandID    OpaqueID                `json:"boundary_command_id,omitempty"`
	OutstandingChildWork []OpaqueID              `json:"outstanding_child_origins"`
	OutstandingDAGRuns   []GoalDAGRunObservation `json:"outstanding_dag_runs,omitempty"`
	PendingInboxItemIDs  []OpaqueID              `json:"pending_inbox_item_ids"`
	Blocker              *GoalBlocker            `json:"blocker,omitempty"`
	TurnFailure          *GoalTurnFailure        `json:"turn_failure,omitempty"`
	Budgets              []GoalBudgetObservation `json:"budget_observations"`
	ObservedAt           time.Time               `json:"observed_at"`
	// CheckIn marks the timer boundary of a goal parked on child work: it
	// continues the goal although that work is still outstanding.
	CheckIn bool `json:"check_in,omitempty"`
	// OperatorStop marks a primary turn stopped by the operator. The goal stays
	// active and parks until the operator sends another message or its check-in.
	OperatorStop bool `json:"operator_stop,omitempty"`
	// HostShutdown marks the boundary of a primary turn the host's own
	// shutdown cut off: no blocker, the goal stays active and records the
	// interruption. HostRestart marks the continuation a later boot starts
	// for that interruption; it continues although child work is outstanding.
	HostShutdown bool `json:"host_shutdown,omitempty"`
	HostRestart  bool `json:"host_restart,omitempty"`
}

// GoalTurnFailure is the redacted terminal cause of a primary goal turn.
type GoalTurnFailure struct {
	Code           Code   `json:"code"`
	Cause          string `json:"cause"`
	ProviderStatus string `json:"provider_status,omitempty"`
	Paced          bool   `json:"paced,omitempty"`
	PacingRequired bool   `json:"pacing_required,omitempty"`
	// Transient is the host's own reading of the provider's typed retryability
	// (safe after backoff) for this one observation; it is not stored or sent.
	Transient bool `json:"-"`
}

const (
	GoalBoundaryContinueReady       = "continuation_ready"
	GoalBoundaryJoinInbox           = "join_existing_inbox"
	GoalBoundaryAwaitChildren       = "await_children"
	GoalBoundaryAwaitOperator       = "await_operator"
	GoalBoundaryNotActive           = "not_active"
	GoalBoundaryCoverageUnavailable = "coverage_unavailable"
)

type GoalContinuationDecision struct {
	DecisionID           OpaqueID                              `json:"decision_id"`
	GoalID               OpaqueID                              `json:"goal_id"`
	GoalRevision         uint64                                `json:"goal_revision"`
	BoundaryOperationID  OpaqueID                              `json:"boundary_operation_id"`
	BoundaryCommandID    OpaqueID                              `json:"boundary_command_id,omitempty"`
	Outcome              string                                `json:"outcome"`
	Reason               string                                `json:"reason,omitempty"`
	TurnFailure          *GoalTurnFailure                      `json:"turn_failure,omitempty"`
	ExistingInboxItems   []OpaqueID                            `json:"existing_inbox_items,omitempty"`
	OutstandingDAGRuns   []GoalDAGRunObservation               `json:"outstanding_dag_runs,omitempty"`
	ContinuationCommand  OpaqueID                              `json:"continuation_command_id,omitempty"`
	Target               GoalTarget                            `json:"target"`
	BudgetObservations   []GoalBudgetObservation               `json:"budget_observations"`
	Admission            *GoalContinuationAdmission            `json:"admission,omitempty"`
	InboxBinding         *GoalContinuationInboxBinding         `json:"inbox_binding,omitempty"`
	RecoveryObservations []GoalContinuationRecoveryObservation `json:"recovery_observations,omitempty"`
	// BootEpoch is the boot of the process that recorded the decision: it,
	// not RecordedAt, says whether a previous process or this one made it.
	// Empty on decisions from builds before boot epochs and on the shutdown
	// boundary a boot records for the previous process; both mean a previous
	// process. RecordedAt is for display and logs.
	BootEpoch  OpaqueID  `json:"boot_epoch,omitempty"`
	RecordedAt time.Time `json:"recorded_at"`
}

// GoalContinuationRecoveryObservation is append-only evidence about host
// recovery of one saved continuation intent. Route fields deliberately omit
// credentials and capability observations.
type GoalContinuationRecoveryObservation struct {
	Disposition string                         `json:"disposition"`
	CauseCode   string                         `json:"cause_code,omitempty"`
	Cause       string                         `json:"cause,omitempty"`
	Target      ConversationCoordinate         `json:"target"`
	Route       *GoalContinuationRecoveryRoute `json:"route,omitempty"`
	ObservedAt  time.Time                      `json:"observed_at"`
}

type GoalContinuationRecoveryRoute struct {
	AccountID             OpaqueID      `json:"account_id"`
	RouteInstanceID       OpaqueID      `json:"route_instance_id"`
	RouteTypeID           OpaqueID      `json:"route_type_id"`
	BillingLaneID         OpaqueID      `json:"billing_lane_id"`
	VendorModelID         string        `json:"vendor_model_id"`
	ExecutionMode         ExecutionMode `json:"execution_mode"`
	ConfigurationRevision uint64        `json:"configuration_revision"`
}

type GoalContinuationAdmission struct {
	GoalID       OpaqueID `json:"goal_id"`
	DecisionID   OpaqueID `json:"decision_id"`
	GoalRevision uint64   `json:"goal_revision"`
	InboxItemID  OpaqueID `json:"inbox_item_id"`
	OperationID  OpaqueID `json:"operation_id"`
	ReceiptID    OpaqueID `json:"receipt_id"`
}

type GoalContinuationInboxBinding struct {
	GoalID      OpaqueID `json:"goal_id"`
	DecisionID  OpaqueID `json:"decision_id"`
	InboxItemID OpaqueID `json:"inbox_item_id"`
}

type GoalInboxAttribution struct {
	GoalID                OpaqueID `json:"goal_id"`
	DecisionID            OpaqueID `json:"decision_id"`
	CausalGoalRevision    uint64   `json:"causal_goal_revision"`
	ContinuationCommandID OpaqueID `json:"continuation_command_id"`
	InboxItemID           OpaqueID `json:"inbox_item_id"`
}

type GoalContinuationAuthority interface {
	EvaluateGoalBoundary(context.Context, GoalContinuationObservation) (GoalContinuationDecision, error)
	BindGoalContinuationInbox(context.Context, GoalContinuationInboxBinding) error
	GoalForContinuationInboxItem(context.Context, OpaqueID) (GoalInboxAttribution, bool, error)
	ListPendingGoalContinuationInboxes(context.Context, OpaqueID, OpaqueID, int) ([]GoalContinuationInboxBinding, error)
	RecordGoalContinuationAdmission(context.Context, GoalContinuationAdmission) error
}

type GoalUsageMembershipWriter interface {
	AttributeUsageAttempt(context.Context, OpaqueID, uint64, OpaqueID, string) error
	LinkGoalChildOrigin(context.Context, OpaqueID, uint64, OpaqueID) error
	RecordGoalChildOriginOutcome(context.Context, OpaqueID, OpaqueID, string, time.Time) error
}

type GoalTargetResolver interface {
	ResolveGoalTarget(context.Context, OpaqueID, OpaqueID, ConversationCoordinate) (GoalTarget, error)
}

type GoalCancellationObservation struct {
	GoalID      OpaqueID `json:"goal_id"`
	OperationID OpaqueID `json:"operation_id"`
	State       string   `json:"state"`
	Cause       string   `json:"cause,omitempty"`
	// BootEpoch is the boot of the process that recorded this observation;
	// empty (older builds) means a previous process. The goal store sets it.
	BootEpoch  OpaqueID  `json:"boot_epoch,omitempty"`
	ObservedAt time.Time `json:"observed_at"`
}

type GoalCancellationObserver interface {
	RecordGoalCancellation(context.Context, GoalCancellationObservation) error
}
