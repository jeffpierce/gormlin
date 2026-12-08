package jobfiles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

var ErrControlReserveCapacity = errors.New("too many job control writes are running at once; retry")

const maxControlReservations = 64
const maxControlReservationBytes = int64(filestore.MaxFileBytes)

type controlCredit struct {
	root  *rootAuthority
	bytes int64
	id    string
}

func (c *controlCredit) release() {
	c.root.controlMu.Lock()
	c.root.controlCount--
	c.root.controlBytes -= c.bytes
	if c.root.controlByID[c.id] == c {
		delete(c.root.controlByID, c.id)
	}
	c.root.controlMu.Unlock()
}

// ControlWriteReservation binds one qualified control transition and an exact
// retained preimage to this root. It is single-use; Close releases unused
// credit, and a write that was attempted, failed or not, releases its credit when it ends.
type ControlWriteReservation struct {
	mu                     sync.Mutex
	store                  *Store
	expected               Job
	next                   Job
	credit                 *controlCredit
	used, attached, closed bool
}

// TryReserveControlWrite freezes the exact envelope and reserves count+bytes
// before the caller writes any new action preparation. Busy and capacity have
// no effect. This never waits on the root's mutation mutex or does file I/O.
func (s *Store) TryReserveControlWrite(ctx context.Context, expected, next Job) (*ControlWriteReservation, error) {
	if s == nil || ctx == nil {
		return nil, ErrStoreClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, err := path(next.ID); err != nil {
		return nil, err
	}
	expected, next = cloneJob(expected), cloneJob(next)
	if next.CreatedAt.IsZero() {
		next.CreatedAt = time.Now().UTC()
	}
	next.UpdatedAt = time.Now().UTC()
	if err := validateControlTransition(expected, next); err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return nil, err
	}
	// The frozen envelope's file on disk, checked as PrepareJSON will check it when the reservation writes.
	// The aggregate quota below still charges the body alone, exactly as before.
	if _, err := filestore.CheckJSONFile(fmt.Sprintf("job %s control envelope", next.ID), data); err != nil {
		return nil, err
	}
	if !s.lifeMu.TryLock() {
		return nil, ErrFinalizationBusy
	}
	defer s.lifeMu.Unlock()
	if s.closed {
		return nil, ErrStoreClosed
	}
	if !s.mu.TryLock() {
		return nil, ErrFinalizationBusy
	}
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, retired := s.retired[next.ID]; retired {
		return nil, ErrFinalizationChanged
	}
	if watch := s.finalization[next.ID]; watch != nil && watch.exhausted {
		return nil, ErrFinalizationChanged
	}
	if !rootAuthorities.TryLock() {
		return nil, ErrFinalizationBusy
	}
	defer rootAuthorities.Unlock()
	root := s.rootAuthority
	if rootAuthorities.byKey[root.key] != root || root.refs < 1 {
		return nil, ErrStoreClosed
	}
	if !root.controlMu.TryLock() {
		return nil, ErrFinalizationBusy
	}
	defer root.controlMu.Unlock()
	size := int64(len(data))
	if root.controlCount >= maxControlReservations || size > maxControlReservationBytes-root.controlBytes {
		return nil, ErrControlReserveCapacity
	}
	if root.controlByID[next.ID] != nil {
		return nil, ErrFinalizationBusy
	}
	if root.controlByID == nil {
		root.controlByID = make(map[string]*controlCredit)
	}
	credit := &controlCredit{root: root, bytes: size, id: next.ID}
	root.controlCount++
	root.controlBytes += size
	root.controlByID[next.ID] = credit
	root.refs++
	return &ControlWriteReservation{store: s, expected: expected, next: next, credit: credit}, nil
}

// WriteDeferred consumes only this reservation's exact frozen transition.
// The caller must flush notify after every outer owner lock is released.
func (r *ControlWriteReservation) WriteDeferred(notify *func()) error {
	if r == nil || notify == nil {
		return ErrFinalizationClosed
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.used {
		return ErrFinalizationClosed
	}
	r.used = true
	*notify = nil
	_, err := r.store.writeControl(r.next, notify, r)
	return err
}

// Close is idempotent. It may briefly take accounting/registry mutexes and
// must run after the operation has returned, not concurrently with its I/O.
func (r *ControlWriteReservation) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	attached, credit, root := r.attached, r.credit, r.credit.root
	r.expected, r.next = Job{}, Job{}
	r.mu.Unlock()
	if !attached {
		credit.release()
	}
	releaseRoot(root)
}
