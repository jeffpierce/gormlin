package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	maxPendingChildCaptures  = 64
	maxPendingCaptureAliases = 1024
	maxPendingCaptureBytes   = 2*filestore.MaxFileBytes + (17 << 20)
)

type pendingCaptureSnapshot struct {
	Command     seam.ChildResultCaptureCommand `json:"command"`
	Producer    seam.WorkProducerIdentity      `json:"producer"`
	Observation seam.ChildResultObservation    `json:"observation"`
	Expected    jobfiles.Job                   `json:"expected"`
	Attempted   jobfiles.Job                   `json:"attempted"`
	StateKnown  bool                           `json:"state_known"`
}

type pendingChildCapture struct {
	root        string
	command     seam.ChildResultCaptureCommand
	producer    seam.WorkProducerIdentity
	resultID    seam.OpaqueID
	originalOp  seam.OpaqueID
	observation []byte // owned immutable encoded observation
	expected    jobfiles.Job
	attempted   jobfiles.Job
	stateKnown  bool
	hold        *pendingCaptureHold
	bytes       int
	aliases     map[seam.OpaqueID]int64
	busy        bool
	wake        chan struct{}
}

var childCapturePending = struct {
	sync.Mutex
	origins  map[string]*pendingChildCapture
	commands map[string]*pendingChildCapture
	controls map[string]int
	bytes    int
	aliases  int
}{origins: map[string]*pendingChildCapture{}, commands: map[string]*pendingChildCapture{}, controls: map[string]int{}}

type childCapturePendingLease struct {
	entry *pendingChildCapture
	claim chan struct{}
	once  sync.Once
}

// Resolve before taking child/placement locks. Different in-process Homes
// handles for one physical profile share the pending identity authority.
func (s *Store) childCapturePendingRoot() (string, error) {
	if s == nil || s.homes == nil || s.homes.Files == nil || s.homes.Jobs == nil || s.homes.Jobs.AuthorityID() == "" {
		return "", producerUnavailable("child_capture_home_missing")
	}
	root, err := filepath.EvalSymlinks(s.homes.Files.Root())
	if err != nil {
		return "", fmt.Errorf("resolve child capture home: %w", err)
	}
	root = filepath.Clean(root)
	if runtime.GOOS == "windows" {
		root = strings.ToLower(root)
	}
	return root, nil
}

func pendingCaptureMapKey(root string, id seam.OpaqueID) string { return root + "\x00" + string(id) }

func pendingCaptureConflict() error {
	return journalError(seam.CodeRouteUnavailable, "child_capture_reconciliation_pending", "A child result is still being reconciled. Retry after its saved state is verified.")
}

func pendingCaptureMatches(entry *pendingChildCapture, producer seam.WorkProducerIdentity, command seam.ChildResultCaptureCommand) bool {
	return entry.producer == producer && entry.command.ChildWorkOriginID == command.ChildWorkOriginID && entry.command.Source == command.Source
}

// claimPendingChildCapture is called before minting a result, and rechecked
// inside the existing per-capture boundary. It waits without holding a mutex.
func claimPendingChildCapture(ctx context.Context, root string, producer seam.WorkProducerIdentity, command seam.ChildResultCaptureCommand) (*childCapturePendingLease, bool, error) {
	return claimChildCapturePending(ctx, root, producer, command, true)
}

// The inner closeout check must never wait for a prior claimant: that owner
// may need the closeout boundary to finish reconciliation and projection.
func tryClaimPendingChildCapture(ctx context.Context, root string, producer seam.WorkProducerIdentity, command seam.ChildResultCaptureCommand) (*childCapturePendingLease, bool, error) {
	return claimChildCapturePending(ctx, root, producer, command, false)
}

func claimChildCapturePending(ctx context.Context, root string, producer seam.WorkProducerIdentity, command seam.ChildResultCaptureCommand, waitForOwner bool) (*childCapturePendingLease, bool, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		childCapturePending.Lock()
		if prior := childCapturePending.commands[pendingCaptureMapKey(root, command.CommandID)]; prior != nil && (!pendingCaptureMatches(prior, producer, command) || prior.aliases[command.CommandID] != command.ProducerRevision) {
			childCapturePending.Unlock()
			return nil, false, admissionConflict("child_capture_command_changed", "This pending child result command belongs to another request.")
		}
		entry := childCapturePending.origins[pendingCaptureMapKey(root, command.ChildWorkOriginID)]
		if entry == nil {
			childCapturePending.Unlock()
			return nil, false, nil
		}
		if !pendingCaptureMatches(entry, producer, command) {
			childCapturePending.Unlock()
			return nil, false, pendingCaptureConflict()
		}
		if entry.busy {
			if !waitForOwner {
				childCapturePending.Unlock()
				return nil, true, pendingCaptureConflict()
			}
			wait := entry.wake
			childCapturePending.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return nil, false, ctx.Err()
			}
		}
		if _, exists := entry.aliases[command.CommandID]; !exists {
			if childCapturePending.aliases >= maxPendingCaptureAliases {
				childCapturePending.Unlock()
				return nil, false, pendingCaptureConflict()
			}
			entry.aliases[command.CommandID] = command.ProducerRevision
			childCapturePending.commands[pendingCaptureMapKey(root, command.CommandID)] = entry
			childCapturePending.aliases++
		}
		entry.busy, entry.wake = true, make(chan struct{})
		childCapturePending.Unlock()
		return &childCapturePendingLease{entry: entry, claim: entry.wake}, true, nil
	}
}

// reservePendingChildCapture freezes everything before a CAS can write. next
// must already be stamped by jobfiles.PrepareActiveReplacement.
func reservePendingChildCapture(root string, producer seam.WorkProducerIdentity, command seam.ChildResultCaptureCommand, observation seam.ChildResultObservation, expected, next jobfiles.Job, stateKnown bool, holds ...*pendingCaptureHold) (*childCapturePendingLease, error) {
	if len(holds) > 1 {
		return nil, admissionProtocol("child_capture_pending_identity", "The pending child result authority is ambiguous.")
	}
	if root == "" || command.CommandID == "" || command.ChildWorkOriginID == "" || observation.ChildWorkOriginID != command.ChildWorkOriginID ||
		observation.Source != command.Source || observation.Producer != producer || observation.ResultID == "" || observation.ReceiptID == "" ||
		expected.ID != string(command.ChildWorkOriginID) || next.ID != expected.ID || expected.Kind != childJobKind || next.Kind != expected.Kind || next.UpdatedAt.IsZero() {
		return nil, admissionProtocol("child_capture_pending_identity", "The pending child result identity is incomplete.")
	}
	// The capture owner loads this root's shared projection before it reserves
	// an attempt. This prevents a later same-root Store from having to adopt an
	// unconfirmed job just to initialize unrelated children.
	childStates.mu.Lock()
	state := childStates.byRoot[root]
	if state != nil {
		state.mu.Lock()
	}
	childStates.mu.Unlock()
	if state == nil {
		return nil, pendingCaptureConflict()
	}
	loaded := state.loaded
	state.mu.Unlock()
	if !loaded {
		return nil, pendingCaptureConflict()
	}
	if len(expected.Body)+len(next.Body) > maxPendingCaptureBytes {
		return nil, pendingCaptureConflict()
	}
	payload, err := json.Marshal(observation)
	if err != nil {
		return nil, fmt.Errorf("freeze pending child result: %w", err)
	}
	retainedBytes := len(payload) + pendingCaptureJobBytes(expected) + pendingCaptureJobBytes(next)
	childCapturePending.Lock()
	defer childCapturePending.Unlock()
	commandKey, originKey := pendingCaptureMapKey(root, command.CommandID), pendingCaptureMapKey(root, command.ChildWorkOriginID)
	if childCapturePending.controls[originKey] != 0 {
		return nil, pendingChildControlConflict()
	}
	if prior := childCapturePending.commands[commandKey]; prior != nil && (!pendingCaptureMatches(prior, producer, command) || prior.aliases[command.CommandID] != command.ProducerRevision) {
		return nil, admissionConflict("child_capture_command_changed", "This pending child result command belongs to another request.")
	}
	if childCapturePending.origins[originKey] != nil || len(childCapturePending.origins) >= maxPendingChildCaptures ||
		childCapturePending.aliases >= maxPendingCaptureAliases || retainedBytes > maxPendingCaptureBytes-childCapturePending.bytes {
		return nil, pendingCaptureConflict()
	}
	entry := &pendingChildCapture{root: root, command: command, producer: producer, resultID: observation.ResultID, originalOp: observation.OriginalOperationID, observation: payload,
		expected: clonePendingCaptureJob(expected), attempted: clonePendingCaptureJob(next), stateKnown: stateKnown, bytes: retainedBytes,
		aliases: map[seam.OpaqueID]int64{command.CommandID: command.ProducerRevision}, busy: true, wake: make(chan struct{})}
	if len(holds) == 1 {
		entry.hold = holds[0]
		if entry.hold != nil {
			entry.hold.retained.Store(true)
		}
	}
	childCapturePending.origins[originKey], childCapturePending.commands[commandKey] = entry, entry
	childCapturePending.bytes += retainedBytes
	childCapturePending.aliases++
	return &childCapturePendingLease{entry: entry, claim: entry.wake}, nil
}

func (lease *childCapturePendingLease) snapshot() (pendingCaptureSnapshot, error) {
	var out pendingCaptureSnapshot
	if lease == nil || lease.entry == nil {
		return out, fmt.Errorf("pending child result lease is unavailable")
	}
	entry := lease.entry
	if err := json.Unmarshal(entry.observation, &out.Observation); err != nil {
		return out, fmt.Errorf("read pending child result snapshot: %w", err)
	}
	out.Command, out.Producer, out.StateKnown = entry.command, entry.producer, entry.stateKnown
	out.Expected, out.Attempted = clonePendingCaptureJob(entry.expected), clonePendingCaptureJob(entry.attempted)
	return out, nil
}

func clonePendingCaptureJob(job jobfiles.Job) jobfiles.Job {
	job.Body = append(json.RawMessage(nil), job.Body...)
	return job
}

func pendingCaptureJobBytes(job jobfiles.Job) int {
	return len(job.Body) + len(job.ID) + len(job.Kind) + len(job.Title) + len(job.State) + len(job.Cause) + len(job.Owner.ConversationID) + len(job.Owner.StandingAgentID) + 256
}

// release leaves the observation pending for exact retry. finishVerified and
// finishNoEffect may be called only after the composing owner has proved the
// named condition; matching a preimage after an uncertain write is not proof.
func (lease *childCapturePendingLease) release() { lease.finish(false) }
func (lease *childCapturePendingLease) finishVerified() {
	if cleanup := lease.finish(true); cleanup != nil {
		cleanup()
	}
}
func (lease *childCapturePendingLease) finishNoEffect() {
	if cleanup := lease.finish(true); cleanup != nil {
		cleanup()
	}
}

// Callers owning an outer lock use this form and run its cleanup after unlock.
func (lease *childCapturePendingLease) finishDetached() func() { return lease.finish(true) }

func (lease *childCapturePendingLease) finish(remove bool) (cleanup func()) {
	if lease == nil || lease.entry == nil {
		return nil
	}
	lease.once.Do(func() {
		childCapturePending.Lock()
		defer childCapturePending.Unlock()
		entry := lease.entry
		if childCapturePending.origins[pendingCaptureMapKey(entry.root, entry.command.ChildWorkOriginID)] != entry || !entry.busy || entry.wake != lease.claim {
			return
		}
		if remove {
			delete(childCapturePending.origins, pendingCaptureMapKey(entry.root, entry.command.ChildWorkOriginID))
			for id := range entry.aliases {
				delete(childCapturePending.commands, pendingCaptureMapKey(entry.root, id))
				childCapturePending.aliases--
			}
			childCapturePending.bytes -= entry.bytes
			if entry.hold != nil {
				entry.hold.retained.Store(false)
				cleanup = entry.hold.close
				entry.hold = nil
			}
		}
		entry.busy = false
		close(entry.wake)
	})
	return cleanup
}
