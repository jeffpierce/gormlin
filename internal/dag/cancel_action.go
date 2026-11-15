package dag

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// These are process-local effects, not durable replay or a DAG writer fence.
// The fixed per-slot charge covers bounded copied identifiers, records, and
// bookkeeping. The producer is an opaque capability retained by its own owner.
const maxCancelActions = 512
const maxTotalCancelActions = 4096
const maxCancelActionIDBytes = 512
const cancelActionCharge = 64 << 10
const maxCancelActionBytes = maxCancelActions * cancelActionCharge
const maxTotalCancelActionBytes = maxTotalCancelActions * cancelActionCharge
const maxCancelActionPage = 64

type cancelActionKey struct{ root, run, command string }
type cancelActionSlot struct {
	root       atomic.Pointer[jobfiles.RootAuthorityLease]
	generation string
	cleanup    atomic.Bool
}
type cancelActionRecord struct {
	key                 cancelActionKey
	slot                *cancelActionSlot
	work                CancelWork
	stop                seam.ChildStopCommand
	capture             seam.ChildResultCaptureCommand
	producer            *conversation.WorkProducer
	producerBound       bool
	producerOwner       *CancelActionProducerOwner
	identity            seam.WorkProducerIdentity
	phase               CancelActionPhase
	stopDisposition     string
	stopOriginalCommand seam.OpaqueID
	originalStop        seam.ChildStopCommand
	stopID              seam.OpaqueID
	workStopCommand     seam.OpaqueID
	workStopSequence    uint64
	operation           seam.OpaqueID
	source              seam.ChildResultSource
	child, parent       seam.ConversationCoordinate
	resultID, receiptID seam.OpaqueID
	response            string
	reported            uint8
	active              bool
	closing             bool
}

// CancelAction is an exclusive process-local claim. ReleaseClaim must run on
// every exit, including panic. An entered phase remains held on error.
type CancelAction struct {
	record   *cancelActionRecord
	released bool
}

// CancelActionProducerOwner represents one Service's producer lifetime. Close
// is nonblocking: entered effects remain unknown while their pointers drain.
type CancelActionProducerOwner struct{ closed atomic.Bool }

func NewCancelActionProducerOwner() *CancelActionProducerOwner { return &CancelActionProducerOwner{} }
func (o *CancelActionProducerOwner) Close() {
	if o != nil && o.closed.CompareAndSwap(false, true) {
		wakeCancelActionCleanup()
	}
}

type CancelActionPhase string

const (
	CancelActionReady           CancelActionPhase = "ready"
	CancelActionStopEntered     CancelActionPhase = "stop_entered"
	CancelActionStopReturned    CancelActionPhase = "stop_returned"
	CancelActionMessageEntered  CancelActionPhase = "message_entered"
	CancelActionMessageReturned CancelActionPhase = "message_returned"
	CancelActionCaptureEntered  CancelActionPhase = "capture_entered"
	CancelActionCaptureReturned CancelActionPhase = "capture_returned"
	CancelActionRecordEntered   CancelActionPhase = "record_entered"
	CancelActionRecordReturned  CancelActionPhase = "record_returned"
)

type CancelActionSnapshot struct {
	Work                CancelWork
	Producer            *conversation.WorkProducer
	ProducerBound       bool
	ProducerAvailable   bool
	ProducerIdentity    seam.WorkProducerIdentity
	StopCommand         seam.ChildStopCommand
	CaptureCommand      seam.ChildResultCaptureCommand
	Phase               CancelActionPhase
	StopDisposition     string
	StopOriginalCommand seam.OpaqueID
	OriginalStopCommand seam.ChildStopCommand
	StopID              seam.OpaqueID
	WorkStopCommand     seam.OpaqueID
	WorkStopSequence    uint64
	OperationID         seam.OpaqueID
	Source              seam.ChildResultSource
	Child, Parent       seam.ConversationCoordinate
	ResultID, ReceiptID seam.OpaqueID
	Response            string
}

var cancelActions = struct {
	sync.Mutex
	once  sync.Once
	wake  chan struct{}
	slots map[*cancelActionSlot]struct{}
	items map[cancelActionKey]*cancelActionRecord
}{wake: make(chan struct{}, 1), slots: make(map[*cancelActionSlot]struct{}), items: make(map[cancelActionKey]*cancelActionRecord)}

func cancelActionID(v string) bool {
	return len(v) > 0 && len(v) <= maxCancelActionIDBytes && utf8.ValidString(v) && !strings.ContainsRune(v, 0)
}
func cancelActionBusy() error {
	return seam.TypedError{Code: seam.CodeDAGHeld, Phase: seam.PhaseCommit, Retryability: seam.RetrySafeAfterBackoff, Fallback: seam.FallbackNever, Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationTransient, Message: "The original cancellation is still pending. Retry after it settles.", UnderlyingCause: seam.UnderlyingCause{Source: "internal/dag", Type: "cancel_action_pending"}}
}
func cancelActionCapacity() error {
	return seam.TypedError{Code: seam.CodeDAGHeld, Phase: seam.PhaseCommit, Retryability: seam.RetrySafeAfterBackoff, Fallback: seam.FallbackNever, Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationTransient, Message: "Cancellation retention is full; the action was not started.", UnderlyingCause: seam.UnderlyingCause{Source: "internal/dag", Type: "cancel_action_capacity"}}
}
func cloneCancelID(v seam.OpaqueID) seam.OpaqueID { return seam.OpaqueID(strings.Clone(string(v))) }
func cloneCancelWork(w CancelWork) CancelWork {
	return CancelWork{RunID: cloneCancelID(w.RunID), TaskID: cloneCancelID(w.TaskID), AttemptID: cloneCancelID(w.AttemptID), WorkOriginID: cloneCancelID(w.WorkOriginID), CommandID: cloneCancelID(w.CommandID)}
}
func validCancelCoordinate(c seam.ConversationCoordinate) bool {
	return cancelActionID(string(c.ConversationID)) && cancelActionID(string(c.StandingAgentID)) && (c.HeadID == "" || cancelActionID(string(c.HeadID)))
}
func cloneCancelCoordinate(c seam.ConversationCoordinate) seam.ConversationCoordinate {
	return seam.ConversationCoordinate{ConversationID: cloneCancelID(c.ConversationID), StandingAgentID: cloneCancelID(c.StandingAgentID), HeadID: cloneCancelID(c.HeadID), Generation: c.Generation}
}
func validCancelWork(w CancelWork) bool {
	return cancelActionID(string(w.RunID)) && cancelActionID(string(w.TaskID)) && cancelActionID(string(w.AttemptID)) && cancelActionID(string(w.WorkOriginID)) && cancelActionID(string(w.CommandID))
}

// An attempt determines the Stop command and an origin names the controlled
// child. A different command cannot own either target until exact resolution.
// Different attempts/origins in one run stay independently stoppable.
func cancelActionTargetError(root string, work CancelWork) error {
	for key, r := range cancelActions.items {
		if key.root == root && (r.work.AttemptID == work.AttemptID || r.work.WorkOriginID == work.WorkOriginID) {
			if r.work.RunID != work.RunID || r.work.TaskID != work.TaskID || r.work.AttemptID != work.AttemptID || r.work.WorkOriginID != work.WorkOriginID {
				return conflict("cancel_action_target", "The cancellation target belongs to a different scope.")
			}
			return cancelActionBusy()
		}
	}
	return nil
}
func oversizedCancelWork(w CancelWork) bool {
	return len(w.RunID) > maxCancelActionIDBytes || len(w.TaskID) > maxCancelActionIDBytes || len(w.AttemptID) > maxCancelActionIDBytes || len(w.WorkOriginID) > maxCancelActionIDBytes || len(w.CommandID) > maxCancelActionIDBytes
}
func wakeCancelActionCleanup() {
	cancelActions.once.Do(func() { go drainCancelActionCleanup() })
	select {
	case cancelActions.wake <- struct{}{}:
	default:
	}
}
func disposeCancelActionSlot(slot *cancelActionSlot) {
	slot.cleanup.Store(true)
	wakeCancelActionCleanup()
}

// BeginCancelAction reserves cleanup capacity before retaining the root. It
// never holds the action mutex over Jobs calls or producer callbacks.
func (s *Store) BeginCancelAction(ctx context.Context, work CancelWork) (*CancelAction, error) {
	if oversizedCancelWork(work) {
		return nil, cancelActionCapacity()
	}
	if ctx == nil || s == nil || s.homes == nil || s.homes.Jobs == nil || !validCancelWork(work) {
		return nil, invalid("cancel_action_scope", "The exact cancellation scope is required.")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// A retained original already owns its cleanup slot, so it remains
	// resumable when the capacity for new actions is exhausted.
	generation, err := s.homes.Jobs.TryAuthorityID(ctx)
	if err != nil {
		return nil, err
	}
	key := cancelActionKey{generation, string(work.RunID), string(work.CommandID)}
	if !cancelActions.TryLock() {
		return nil, cancelActionBusy()
	}
	if prior := cancelActions.items[key]; prior != nil {
		if prior.work != work {
			cancelActions.Unlock()
			return nil, conflict("cancel_action_changed", "The cancellation command belongs to a different scope.")
		}
		if prior.active || prior.closing {
			cancelActions.Unlock()
			return nil, cancelActionBusy()
		}
		prior.active = true
		cancelActions.Unlock()
		return &CancelAction{record: prior}, nil
	}
	if err := cancelActionTargetError(generation, work); err != nil {
		cancelActions.Unlock()
		return nil, err
	}
	rootSlots := 0
	for slot := range cancelActions.slots {
		if slot.generation == generation {
			rootSlots++
		}
	}
	if rootSlots >= maxCancelActions || rootSlots*cancelActionCharge >= maxCancelActionBytes || len(cancelActions.slots) >= maxTotalCancelActions || len(cancelActions.slots)*cancelActionCharge >= maxTotalCancelActionBytes {
		cancelActions.Unlock()
		return nil, cancelActionCapacity()
	}
	slot := &cancelActionSlot{generation: generation}
	cancelActions.slots[slot] = struct{}{}
	cancelActions.Unlock()
	retained := false
	defer func() {
		if !retained {
			disposeCancelActionSlot(slot)
		}
	}()
	root, err := s.homes.Jobs.TryRetainRootAuthority(ctx)
	if err != nil {
		disposeCancelActionSlot(slot)
		return nil, err
	}
	slot.root.Store(root)
	if root.Generation() != generation {
		return nil, cancelActionBusy()
	}
	if err = ctx.Err(); err != nil {
		disposeCancelActionSlot(slot)
		return nil, err
	}
	work = cloneCancelWork(work)
	key = cancelActionKey{root.Generation(), string(work.RunID), string(work.CommandID)}
	hash := sha256.Sum256([]byte("gormlin.dag.stop.v1:" + string(work.AttemptID)))
	stop := seam.ChildStopCommand{CommandID: seam.OpaqueID(hex.EncodeToString(hash[:])), ChildWorkOriginID: work.WorkOriginID, ProducerRevision: 1}
	capture := seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ChildWorkOriginID: work.WorkOriginID, ProducerRevision: 1}
	if !cancelActions.TryLock() {
		disposeCancelActionSlot(slot)
		return nil, cancelActionBusy()
	}
	if prior := cancelActions.items[key]; prior != nil {
		if prior.work != work {
			cancelActions.Unlock()
			disposeCancelActionSlot(slot)
			return nil, conflict("cancel_action_changed", "The cancellation command belongs to a different scope.")
		}
		if prior.active || prior.closing {
			cancelActions.Unlock()
			disposeCancelActionSlot(slot)
			return nil, cancelActionBusy()
		}
		prior.active = true
		cancelActions.Unlock()
		disposeCancelActionSlot(slot)
		return &CancelAction{record: prior}, nil
	}
	if err := cancelActionTargetError(key.root, work); err != nil {
		cancelActions.Unlock()
		return nil, err
	}
	r := &cancelActionRecord{key: key, slot: slot, work: work, stop: stop, capture: capture, phase: CancelActionReady, active: true}
	cancelActions.items[key] = r
	retained = true
	cancelActions.Unlock()
	return &CancelAction{record: r}, nil
}

func (a *CancelAction) locked() (*cancelActionRecord, error) {
	if a == nil || a.released || a.record == nil || !a.record.active || a.record.closing || cancelActions.items[a.record.key] != a.record {
		return nil, cancelActionBusy()
	}
	return a.record, nil
}

func (a *CancelAction) Snapshot() (CancelActionSnapshot, error) {
	if !cancelActions.TryLock() {
		return CancelActionSnapshot{}, cancelActionBusy()
	}
	defer cancelActions.Unlock()
	r, err := a.locked()
	if err != nil {
		return CancelActionSnapshot{}, err
	}
	return CancelActionSnapshot{Work: r.work, Producer: r.producer, ProducerBound: r.producerBound, ProducerAvailable: r.producer != nil && r.producerOwner != nil && !r.producerOwner.closed.Load(), ProducerIdentity: r.identity, StopCommand: r.stop, CaptureCommand: r.capture, Phase: r.phase, StopDisposition: r.stopDisposition, StopOriginalCommand: r.stopOriginalCommand, OriginalStopCommand: r.originalStop, StopID: r.stopID, WorkStopCommand: r.workStopCommand, WorkStopSequence: r.workStopSequence, OperationID: r.operation, Source: r.source, Child: r.child, Parent: r.parent, ResultID: r.resultID, ReceiptID: r.receiptID, Response: r.response}, nil
}
