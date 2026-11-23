package jobfiles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// ErrWriteUnconfirmed is kept as a name for callers that still test for it.
// Nothing in this package returns it any more: a write that fails reports its
// own error, logs "job file write failed" and leaves nothing behind.
var ErrWriteUnconfirmed = errors.New("job file write was not confirmed")

// ErrNoUncertainWrite is what the claim functions answer: no write of this job
// is waiting to be resolved, because a failed write leaves no marker.
var ErrNoUncertainWrite = errors.New("no retained in-process job write attempt")

// sameFileWait bounds how long a writer waits for an earlier write of the same
// job that is still doing its file I/O outside the store mutex.
const sameFileWait = 2 * time.Second

// Stages of a failed physical write, logged as "stage".
const (
	stageBeforeRename = "before_rename" // the replacement never started: the file is untouched
	stageReplace      = "replace"       // rename or sync failed: the file holds the old or the new bytes
)

var errWritePanicked = errors.New("the write panicked")

// Encoding and the file-size bound are provable prewrite failures. Perform
// them before installing the in-flight entry or exposing a notify slot.
func validateEnvelopeWrite(job Job) error {
	data, err := json.MarshalIndent(job, "", "  ")
	if err != nil {
		return fmt.Errorf("encode job %s: %w", job.ID, err)
	}
	if len(data) > filestore.MaxFileBytes {
		return fmt.Errorf("job %s exceeds the retained envelope size bound", job.ID)
	}
	return nil
}

// uncertainEnvelope is one envelope write while it is running. It exists from
// just before the physical write until the write returns, success or failure
// (completeEnvelopeWriteLocked, failEnvelopeWriteLocked); it never outlives the
// call that made it, so a failed write cannot block a later one.
type uncertainEnvelope struct {
	job         Job
	home        string
	watch       *finalizationWatch
	revision    uint64
	control     *controlCredit
	originalPin *FinalizationPin
	inFlight    bool   // root mutex released: the physical writer has not returned yet
	stage       string // set by physicalWrite
}

// writeEnvelopeLocked records the write in flight, runs it, and on failure
// settles it (log, in-memory state) before returning the writer's own error.
// On success the caller projects the index and calls completeEnvelopeWriteLocked.
// Caller already holds the root mutex and has invalidated other observations.
func (s *Store) writeEnvelopeLocked(home string, job Job) (err error) {
	return s.writeEnvelopeWithControlLocked(home, job, nil, nil)
}

func (s *Store) writeEnvelopeWithControlLocked(home string, job Job, reservation *ControlWriteReservation, originalPin *FinalizationPin) (err error) {
	entry, err := s.installEnvelopeAttemptLocked(home, job, reservation, originalPin)
	if err != nil {
		return err
	}
	finished := false
	defer func() {
		if finished && err == nil {
			return
		}
		cause := err
		if !finished {
			cause = errWritePanicked
		}
		s.failEnvelopeWriteLocked(entry, cause)
	}()
	err = s.physicalWrite(entry)
	finished = true
	return err
}

// installEnvelopeAttemptLocked publishes the write in flight before physical I/O.
func (s *Store) installEnvelopeAttemptLocked(home string, job Job, reservation *ControlWriteReservation, originalPin *FinalizationPin) (*uncertainEnvelope, error) {
	root := s.rootAuthority
	if err := s.checkEnvelopeAdmissionLocked(job.ID); err != nil {
		return nil, err
	}
	if reservation != nil && (reservation.credit == nil || reservation.credit.root != root || reservation.attached || !reflect.DeepEqual(reservation.next, job)) {
		return nil, ErrFinalizationChanged
	}
	if !retainRoot(root) {
		return nil, ErrStoreClosed
	}
	if root.finalization == nil {
		root.finalization = make(map[string]*finalizationWatch)
	}
	watch := root.finalization[job.ID]
	if watch == nil {
		watch = &finalizationWatch{}
		root.finalization[job.ID] = watch
	}
	if watch.exhausted {
		releaseRoot(root)
		return nil, ErrFinalizationChanged
	}
	watch.refs++
	entry := &uncertainEnvelope{job: cloneJob(job), home: home, watch: watch, revision: watch.revision, originalPin: originalPin}
	if reservation != nil {
		entry.control = reservation.credit
		reservation.attached = true
	}
	if root.uncertainWrites == nil {
		root.uncertainWrites = make(map[string]*uncertainEnvelope)
	}
	root.uncertainWrites[job.ID] = entry
	return entry, nil
}

// physicalWrite does the file I/O and records, for a failure, how far it got.
func (s *Store) physicalWrite(entry *uncertainEnvelope) error {
	name := entry.home + "/" + entry.job.ID + ".json"
	entry.stage = stageReplace
	if s.writeJSON != nil {
		// Test or other injected writers have no trusted stage provenance.
		return s.writeJSON(name, entry.job)
	}
	blockedBeforeRename, err := s.files.WriteJSONWithReplacementProbe(name, entry.job)
	if err != nil && blockedBeforeRename {
		entry.stage = stageBeforeRename
	}
	return err
}

// completeEnvelopeWriteLocked ends the in-flight entry of id: after the write
// and its index projection succeeded, or (failEnvelopeWriteLocked) after it failed.
func (s *Store) completeEnvelopeWriteLocked(id string) {
	entry := s.uncertainWrites[id]
	if entry == nil {
		panic("jobfiles: missing retained write attempt")
	}
	delete(s.uncertainWrites, id)
	delete(s.rereads, id) // a committed write is the newest word on this file
	dropUncertainWatchLocked(s.rootAuthority, id, entry.watch)
	if entry.control != nil {
		entry.control.release()
	}
	releaseRoot(s.rootAuthority)
}

// checkEnvelopeAdmissionLocked refuses only what could corrupt: a second write
// of the same file while an earlier one is still inside its file I/O, and an
// exhausted revision counter. A failed earlier write is not a reason to refuse.
func (s *Store) checkEnvelopeAdmissionLocked(id string) error {
	if s.uncertainWrites[id] != nil {
		return fmt.Errorf("job %s: an earlier write of this job is still running: %w", id, ErrFinalizationBusy)
	}
	if watch := s.finalization[id]; watch != nil && watch.exhausted {
		return ErrFinalizationChanged
	}
	return nil
}

// awaitSameFileLocked lets an earlier write of the same job finish its file I/O
// (pinned writers release the store mutex for it). It waits on this job only;
// every other job's reads and writes proceed meanwhile. Returns with mu held.
func (s *Store) awaitSameFileLocked(id string) error {
	if s.uncertainWrites[id] == nil {
		return nil
	}
	deadline := time.Now().Add(sameFileWait)
	for s.uncertainWrites[id] != nil {
		if time.Now().After(deadline) {
			return fmt.Errorf("job %s: an earlier write of this job is still running after %s: %w", id, sameFileWait, ErrFinalizationBusy)
		}
		s.mu.Unlock()
		time.Sleep(time.Millisecond)
		s.mu.Lock()
	}
	return nil
}

func dropUncertainWatchLocked(root *rootAuthority, id string, watch *finalizationWatch) {
	if root.finalization[id] == watch {
		watch.refs--
		if watch.refs == 0 {
			delete(root.finalization, id)
		}
	}
}

// refuseUncertainLocked never refuses. It remains only so readers that have not
// been cleaned up yet still compile; a failed write leaves nothing to refuse on.
func (s *Store) refuseUncertainLocked(string) error { return nil }

// UncertainWrite is the claim type the old marker protocol handed out. No claim
// is ever granted now, so none of its methods is reachable.
type UncertainWrite struct {
	mu       sync.Mutex
	root     *rootAuthority
	entry    *uncertainEnvelope
	release  func()
	verified bool
	closed   bool
}

// ClaimUncertainWrite answers that nothing is waiting: a failed write leaves no
// marker. Callers take their existing "no marker" branch.
func (s *Store) ClaimUncertainWrite(id string) (*UncertainWrite, Job, bool, error) {
	if _, err := path(id); err != nil {
		return nil, Job{}, false, err
	}
	return nil, Job{}, false, fmt.Errorf("job %s: %w", id, ErrNoUncertainWrite)
}

// TryClaimUncertainWriteForPin answers like ClaimUncertainWrite.
func (s *Store) TryClaimUncertainWriteForPin(ctx context.Context, id string, pin *FinalizationPin) (claim *UncertainWrite, job Job, archived bool, err error) {
	if s == nil || ctx == nil || pin == nil {
		return nil, Job{}, false, ErrFinalizationClosed
	}
	if _, err := path(id); err != nil {
		return nil, Job{}, false, err
	}
	if err := ctx.Err(); err != nil {
		return nil, Job{}, false, err
	}
	return nil, Job{}, false, ErrNoUncertainWrite
}
