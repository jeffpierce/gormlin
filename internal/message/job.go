package message

import (
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolload"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// dispatchJob is exactly what the worker needs to run one accepted operation.
type dispatchJob struct {
	lastFailurePaced bool
	lastPacedRoute   providerRouteKey
	// outputMediaDecision is the last logged image-output capability, so a
	// tool loop's redispatches log a change, not every round.
	outputMediaDecision     string
	inboxBoundaryItems      []seam.OpaqueID
	inboxBoundaryHumanInput seam.OpaqueID
	// The provider attempt already surfaced a failed delivery-state write.
	// Finalization must not replace that write with a Failed settlement.
	inboxDeliveryWriteFailed bool
	latestHumanInput         atomic.Pointer[string]
	working                  *seam.WorkingTurnSequence
	policyStream             *sequencedSink
	policyResponseParts      []seam.ContentBlock
	policyOuterRequest       *seam.DispatchRequest // runtime only; never serialized
	policySummary            *policySummaryCursor
	summaryCard              *compactionCard // the live chat card of the compaction being prepared
	policySuspended          bool
	// policyRestoreCause is the last full cause the restore loop logged for a
	// saved-summary rebuild failure, so a retry once a second logs it once.
	policyRestoreCause     string
	policyRuntime          *policyRuntimeSelection
	policyLastEffect       *policyRuntimeSelection
	policyProviderSource   *seam.PolicyParkResume
	policyResume           *seam.PolicyParkResume
	policyAccepted         *seam.Accepted // original source; runtime only
	policyNativeDecision   *seam.ContinuationDecision
	policyRuntimeControl   *seam.ContinuationControl
	policyPendingRequest   *seam.DispatchRequest // exact restored prepared boundary; consumed once
	policyRestore          *policyCheckpointState
	keyframe               *harnessKeyframeParts
	hostDefinitions        []seam.ToolDefinition
	toolLoad               *toolload.Set             // deferred tool loading for this operation; nil when nothing is deferred
	admitted               *tools.AdmittedTools      // the role's tool set; nil admits all
	hostToolPolicy         seam.HostToolWindowPolicy // the adapter's, when it withholds tools a window cannot hold
	skills                 *seam.SkillCatalog
	nativeRefresh          *seam.NativeCatalogRefreshRef
	provider               providerSnapshot
	possibleProviderEffect bool
	usageAttemptIDs        []seam.OpaqueID
	nextUsageAttemptID     seam.OpaqueID
	currentAttemptEffect   bool
	currentAttemptEffectAt time.Time
	currentUsageAttemptID  seam.OpaqueID
	httpRetryBinding       *seam.BindingCoordinate
	httpRetryBillingLane   string
	// currentAttemptModel/Route: the admitted attempt's vendor model and route,
	// copied from its usage attribution at admission (usage.go).
	currentAttemptModel, currentAttemptRoute string
	partialContent                           []seam.ContentBlock
	partialToolCalls                         []seam.ToolCall
	finalWorkingStart                        uint64
	lastProviderEndTurn                      bool
	finalAssistantReport                     *seam.AssistantReportReference
	ready                                    chan struct{}
	cmd                                      seam.SendCommand
	binding                                  seam.BindingCoordinate
	routeModel                               *seam.RouteModelCoordinate
	agentDefinition                          *seam.StandingAgentDefinition
	personalPalaceFailure                    string // first-use ensure outcome for this operation
	sink                                     Sink
	op                                       *opState
	dispatchStartedAt                        *time.Time
	acceptedAt                               time.Time
	queuedAt                                 time.Time
	receiptID                                seam.OpaqueID
	// preparedEstimate is the estimated input of the last prepared provider
	// request; contextOverflow is set only during one overflow recovery;
	// rejectedSummary is set when a context-summary request was rejected as
	// too long during this provider request's preparation.
	preparedEstimate int64
	contextOverflow  *contextOverflowRecovery
	rejectedSummary  *rejectedRequest
	// requestedBy names the MCP server a sampling side job runs for
	// (sampling.go); empty for the turn's own requests.
	requestedBy string
	// providerRejectedImages is set for the rest of the operation once the
	// provider refused its images (image_provider_rejection.go): every later
	// request replaces non-newest images with placeholders.
	providerRejectedImages bool
	// nativeThreadSeed is set while Gormlin summarizes the whole conversation
	// so a new native thread starts from that summary (context_native_seed.go).
	nativeThreadSeed bool
}

func (job *dispatchJob) latestHumanInputID() seam.OpaqueID {
	value := job.latestHumanInput.Load()
	if value == nil {
		return ""
	}
	return seam.OpaqueID(*value)
}

func (job *dispatchJob) setLatestHumanInputID(id seam.OpaqueID) {
	value := string(id)
	job.latestHumanInput.Store(&value)
}
