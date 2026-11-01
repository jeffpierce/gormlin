package seam

// Admission types shared across host-owned lanes. These are types only: no
// queue, gate, or executor lives in the seam. The host that owns a lane
// implements the behavior; this file gives every leaf one vocabulary.

// AdmissionLane is one of the three independent admission lanes of rule A2
// (browser-host-admission.v1.md:105-109).
//
// Capacity is independent per lane: cancel and diagnostic admission never
// queue behind command admission, and a full or stalled command queue cannot
// consume the capacity that admits a cancel or a diagnostic. Rule A1 is the
// companion constraint F01 depends on: chat is not routed through the Browser
// host at all, so a wedged Browser operation leaves NEW-message acceptance
// responsive.
type AdmissionLane string

const (
	// LaneCommand admits navigation, lifecycle, host/page messaging, and
	// bounds work.
	LaneCommand AdmissionLane = "command"
	// LaneCancel admits cancellation of an in-flight operation.
	LaneCancel AdmissionLane = "cancel"
	// LaneDiagnostic admits state queries and progress/liveness reads, and is
	// answerable from host-owned state while an executor is stuck (rule A3).
	LaneDiagnostic AdmissionLane = "diagnostic"
)

// AdmissionLanes returns the three lanes in contract order.
func AdmissionLanes() []AdmissionLane {
	return []AdmissionLane{LaneCommand, LaneCancel, LaneDiagnostic}
}

// Valid reports whether l is one of the three contract lanes.
func (l AdmissionLane) Valid() bool {
	switch l {
	case LaneCommand, LaneCancel, LaneDiagnostic:
		return true
	}
	return false
}

// Admission behavior after SEND-L14, the current Jeff ruling, and PAPER-I26's
// export map supersedes the earlier bounded-queue contract:
//
//	Q1. Valid work appends to an unbounded FIFO without waiting for its drainer.
//	    Capacity is never a refusal reason; queue depth and wait are observed.
//	Q2. The lanes reject only invalid targets or work submitted after shutdown.
//	Q3. A rejection carries the envelope correlation, lane, and an observed
//	    depth. Bound is zero because these FIFOs have no configured ceiling.
//
// Rule A4 adds the generation fence: a command admitted against a controller
// or session generation that has since been replaced fails typed with
// RejectInvalidTarget and does not land on the successor.

// RejectionCode includes retained legacy values; Lanes does not produce a
// capacity rejection under the current admission contract.
type RejectionCode string

const (
	// RejectQueueFull is retained for wire compatibility with older clients.
	// Current lane admission never emits it.
	RejectQueueFull RejectionCode = "queue_full"
	// RejectHostUnavailable means there is no live host thread/pump: not yet
	// started, failed, or closed.
	RejectHostUnavailable RejectionCode = "host_unavailable"
	// RejectDispatchTimeout means the work was queued but not started within
	// the admission deadline, and was cancelled before start.
	RejectDispatchTimeout RejectionCode = "dispatch_timeout"
	// RejectStalledExecutor means the progress watchdog reports the executor
	// over threshold, so the work was refused rather than queued behind a
	// wedge.
	RejectStalledExecutor RejectionCode = "stalled_executor"
	// RejectInvalidTarget means an unknown or superseded
	// controller/session/generation.
	RejectInvalidTarget RejectionCode = "invalid_target"
	// RejectShuttingDown means a session shutdown or UDF move is in progress.
	RejectShuttingDown RejectionCode = "shutting_down"
)

// QueueDepth is one lane's observed queued work. Bound is zero for the
// unbounded FIFO contract; Depth is the real queued count at capture time.
type QueueDepth struct {
	Lane  AdmissionLane `json:"lane"`
	Bound int           `json:"bound"`
	Depth int           `json:"depth"`
}

// Rejection is the typed rejection event of rule Q3.
type Rejection struct {
	Envelope

	Lane AdmissionLane `json:"lane"`
	Code RejectionCode `json:"code"`
	// Bound is zero when the lane has no configured ceiling.
	Bound int `json:"bound"`
	// ObservedDepth is the depth measured at the rejection decision point.
	ObservedDepth int `json:"observed_depth"`
	// Error is the typed error the submitter receives, when one is minted.
	Error *TypedError `json:"error"`
}

// CancelOutcome is the exact set of observable cancel outcomes
// (browser-host-admission.v1.md:172-176, rule C5).
//
// A cancel CAN promise removal of work that has not started, no new dependent
// effects after acknowledgement, and a terminal typed event for the target. It
// CANNOT promise stopping an engine effect already in flight or synchronous
// confirmation. An unobserved effect is reported as effect_unobserved, never
// resolved by assumption.
type CancelOutcome string

const (
	CancelledBeforeStart   CancelOutcome = "cancelled_before_start"
	CompletedBeforeCancel  CancelOutcome = "completed_before_cancel"
	CancelEffectUnobserved CancelOutcome = "effect_unobserved"
	CancelNotFound         CancelOutcome = "not_found"
)
