// authority_op_state.go owns the per-operation lifecycle state the Authority keeps: opState (one operation's
// host-owned state, guarded by Authority.mu) and operatorWaitRequest. Moved out of authority.go, which keeps
// the Authority itself, its construction and its sink and catalog types.

package message

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// opState is one operation's host-owned lifecycle state.
//
// Ownership: every field is owned by Authority and guarded by Authority.mu,
// EXCEPT cancelFunc, which opState alone calls (Authority.Cancel reads it
// under mu, then calls it after releasing mu, so the context.CancelFunc
// contract — safe to call from any goroutine, any number of times — is what
// keeps that release/call split safe without a second lock).
type opState struct {
	configRevision           seam.ConfigRevision
	permissionTier           seam.ResolvedPermissionTier
	workspaceRoot            string
	workspaceSource          string
	workspaceRevision        int64
	standingAgentID          seam.OpaqueID
	conversationID           seam.OpaqueID
	operationID              seam.OpaqueID
	traceID                  seam.OpaqueID
	commandID                seam.OpaqueID
	binding                  seam.BindingCoordinate
	routeModel               *seam.RouteModelCoordinate
	generalSettings          seam.GeneralSettings
	requestSettings          *seam.ModelRequestSettings
	usageMetadata            seam.UsageBindingMetadata // Immutable attribution selected at acceptance.
	cancelFunc               context.CancelFunc
	cancelCauseFunc          context.CancelCauseFunc
	cancellationCause        CancellationCause
	ownedChildren            map[seam.OpaqueID]*ownedTurnChild
	childStopStarted         bool
	childStopDone            chan struct{}
	childStopCause           CancellationCause
	childStopSummary         ChildStopSummary
	acceptedAt               time.Time
	attemptID                seam.OpaqueID
	journalAdmitted          bool
	contextRolloverID        seam.OpaqueID
	contextCompactionTrigger string
	compaction               *compactionCard // live chat card of a /compact (controlled) turn
	// compactionStoppedNote is the retained account of a /compact the operator
	// stopped; the live card is not kept, so the stopped turn commits this text.
	compactionStoppedNote  string
	forceContextSummary    bool
	summary                *opSummary // this operation's manual summary, answering repeated requests
	goalExecution          *seam.GoalExecutionSnapshot
	goalControlEvents      []seam.GoalControlEvent
	relatedGoalContext     []seam.GoalReferenceContext
	relatedGoalContextRead bool
	goalCaptureErr         error

	dispatchStarted      bool
	cancelRequested      bool
	shutdownCancellation bool
	terminal             bool

	executionActive     bool
	parked              bool
	policyParkID        seam.OpaqueID
	operatorWaitCallID  string
	operatorWaitActive  bool
	operatorWaitRunning bool
	operatorWaitStarted time.Time
	operatorWaitQueue   []*operatorWaitRequest
	hostCalls           int
	hostGate            chan struct{}
	hostCallsChanged    chan struct{}
	ordinary            *ordinaryControlState
	inboxStartItems     []seam.OpaqueID
	workAdmissionSlot   bool
	pendingWork         *pendingWorkAttempt
	pendingGUI          *pendingGUIAttempt
}

type operatorWaitRequest struct {
	callID string
	ready  chan struct{}
}
