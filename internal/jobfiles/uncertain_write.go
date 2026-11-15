package jobfiles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sync"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// ErrWriteUnconfirmed is a hold, not proof that a write failed or succeeded.
var ErrWriteUnconfirmed = errors.New("job write outcome is unconfirmed; reconcile its exact retained attempt")

// ErrNoUncertainWrite only reports absence of a marker in this live root
// generation; it does not prove that an earlier process had no effect.
var ErrNoUncertainWrite = errors.New("no retained in-process job write attempt")

// Bound retained in-memory obligations; never evict an unresolved attempt.
const maxUncertainWrites = 1024

// Encoding and the file-size bound are provable prewrite failures. Perform
// them before installing an attempted marker or exposing a notify slot.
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

type uncertainEnvelope struct {
	job         Job
	home        string
	watch       *finalizationWatch
	revision    uint64
	control     *controlCredit
	originalPin *FinalizationPin
	inFlight    bool // root mutex: physical writer has not returned yet
}

// writeEnvelopeLocked installs the exact attempt and root hold before I/O.
// Caller already holds the root mutex and has invalidated other observations.
func (s *Store) writeEnvelopeLocked(home string, job Job) (err error) {
	return s.writeEnvelopeWithControlLocked(home, job, nil, nil)
}

func (s *Store) writeEnvelopeWithControlLocked(home string, job Job, reservation *ControlWriteReservation, originalPin *FinalizationPin) (err error) {
	entry, err := s.installEnvelopeAttemptLocked(home, job, reservation, originalPin)
	if err != nil {
		return err
	}
	return s.writeInstalledEnvelopeLocked(entry)
}

// installEnvelopeAttemptLocked publishes the exact owner before physical I/O.
func (s *Store) installEnvelopeAttemptLocked(home string, job Job, reservation *ControlWriteReservation, originalPin *FinalizationPin) (*uncertainEnvelope, error) {
	root := s.rootAuthority
	if reservation == nil {
		if err := s.checkEnvelopeAdmissionLocked(job.ID); err != nil {
			return nil, err
		}
	} else {
		if reservation.credit == nil || reservation.credit.root != root || reservation.attached || !reflect.DeepEqual(reservation.next, job) {
			return nil, ErrFinalizationChanged
		}
		if err := s.refuseUncertainLocked(job.ID); err != nil {
			return nil, err
		}
		if watch := s.finalization[job.ID]; watch != nil && watch.exhausted {
			return nil, ErrFinalizationChanged
		}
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

func (s *Store) writeInstalledEnvelopeLocked(entry *uncertainEnvelope) (err error) {
	name := entry.home + "/" + entry.job.ID + ".json"
	if s.writeJSON != nil {
		// Test or other injected writers have no trusted stage provenance.
		err = s.writeJSON(name, entry.job)
	} else {
		var blockedBeforeRename bool
		blockedBeforeRename, err = s.files.WriteJSONWithReplacementProbe(name, entry.job)
		if err != nil && blockedBeforeRename {
			s.completeEnvelopeWriteLocked(entry.job.ID)
		}
	}
	if err != nil {
		return err
	}
	return nil
}

// completeEnvelopeWriteLocked is called only after the writer and its local
// cache projection both succeed. A panic before that point retains the exact
// marker, including a panic immediately after the physical write returns.
func (s *Store) completeEnvelopeWriteLocked(id string) {
	entry := s.uncertainWrites[id]
	if entry == nil {
		panic("jobfiles: missing retained write attempt")
	}
	delete(s.uncertainWrites, id)
	dropUncertainWatchLocked(s.rootAuthority, id, entry.watch)
	if entry.control != nil {
		entry.control.release()
	}
	releaseRoot(s.rootAuthority)
}

func (s *Store) checkEnvelopeAdmissionLocked(id string) error {
	if err := s.refuseUncertainLocked(id); err != nil {
		return err
	}
	if len(s.uncertainWrites) >= maxUncertainWrites {
		return fmt.Errorf("%w: retained-write recovery capacity is full", ErrWriteUnconfirmed)
	}
	if watch := s.finalization[id]; watch != nil && watch.exhausted {
		return ErrFinalizationChanged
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

func (s *Store) refuseUncertainLocked(id string) error {
	if s.uncertainWrites[id] != nil {
		return fmt.Errorf("job %s: %w", id, ErrWriteUnconfirmed)
	}
	return nil
}

// UncertainWrite retains a claim on one root-owned original attempt. Claims do
// not change it; Close is called after releasing all owner locks.
type UncertainWrite struct {
	mu       sync.Mutex
	root     *rootAuthority
	entry    *uncertainEnvelope
	release  func()
	verified bool
	closed   bool
}

// ClaimUncertainWrite returns the frozen attempted envelope and its exact
// archived/active home. Missing means no in-process marker, not no prior effect.
func (s *Store) ClaimUncertainWrite(id string) (*UncertainWrite, Job, bool, error) {
	if _, err := path(id); err != nil {
		return nil, Job{}, false, err
	}
	release, err := s.RetainAuthority()
	if err != nil {
		return nil, Job{}, false, err
	}
	s.mu.Lock()
	entry := s.uncertainWrites[id]
	if entry == nil {
		s.mu.Unlock()
		release()
		return nil, Job{}, false, fmt.Errorf("job %s: %w", id, ErrNoUncertainWrite)
	}
	if entry.inFlight {
		s.mu.Unlock()
		release()
		return nil, Job{}, false, ErrFinalizationBusy
	}
	result := &UncertainWrite{root: s.rootAuthority, entry: entry, release: release}
	job, archived := cloneJob(entry.job), entry.home == ArchiveFolder
	s.mu.Unlock()
	return result, job, archived, nil
}

// TryClaimUncertainWriteForPin admits only the marker installed by this
// exact original pinned write. Generic and peer attempts cannot be adopted.
// It never waits on lifecycle, pin, root, or authority-registry mutexes and
// does no filesystem I/O; callers still compare their frozen operation fields.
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
	done := ctx.Done()
	cancellationCause := false
	// Registered before lock defers, so no context method runs under locks.
	defer func() {
		if cancellationCause {
			err = ctx.Err()
			if err == nil {
				err = context.Canceled
			}
		}
	}()
	if !s.lifeMu.TryLock() {
		return nil, Job{}, false, ErrFinalizationBusy
	}
	defer s.lifeMu.Unlock()
	if s.closed {
		return nil, Job{}, false, ErrStoreClosed
	}
	if !pin.mu.TryLock() {
		return nil, Job{}, false, ErrFinalizationBusy
	}
	defer pin.mu.Unlock()
	if pin.closed || pin.guarded || !pin.attempted || pin.id != id || pin.root != s.rootAuthority {
		return nil, Job{}, false, ErrFinalizationChanged
	}
	root := s.rootAuthority
	if !root.mu.TryLock() {
		return nil, Job{}, false, ErrFinalizationBusy
	}
	defer root.mu.Unlock()
	select {
	case <-done:
		cancellationCause = true
		return nil, Job{}, false, context.Canceled
	default:
	}
	entry := root.uncertainWrites[id]
	if entry == nil {
		return nil, Job{}, false, ErrNoUncertainWrite
	}
	if entry.inFlight {
		return nil, Job{}, false, ErrFinalizationBusy
	}
	if entry.originalPin != pin || entry.watch != pin.watch || entry.revision != pin.revision || entry.watch.exhausted || entry.watch.revision != entry.revision {
		return nil, Job{}, false, ErrFinalizationChanged
	}
	if root.activeSidecars[id] != 0 {
		return nil, Job{}, false, ErrFinalizationBusy
	}
	if !rootAuthorities.TryLock() {
		return nil, Job{}, false, ErrFinalizationBusy
	}
	defer rootAuthorities.Unlock()
	if rootAuthorities.byKey[root.key] != root || root.refs < 1 {
		return nil, Job{}, false, ErrStoreClosed
	}
	root.refs++
	var once sync.Once
	release := func() { once.Do(func() { releaseRoot(root) }) }
	claim = &UncertainWrite{root: root, entry: entry, release: release}
	return claim, cloneJob(entry.job), entry.home == ArchiveFolder, nil
}
