package jobs

import (
	"context"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type mutationKey struct {
	authority string
	job       seam.OpaqueID
}
type mutationEntry struct {
	token chan struct{}
	refs  int
}

var commandMutations = struct {
	sync.Mutex
	entries map[mutationKey]*mutationEntry
}{entries: make(map[mutationKey]*mutationEntry)}

// beginMutation admits a single command-job RMW per authority and job. The
// per-job token is not a root-wide I/O lock. The caller must release it after
// its Store lock and before callbacks or notifications.
func (s *Store) beginMutation(ctx context.Context, id seam.OpaqueID) (func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if s == nil || s.jobs == nil || id == "" {
		return nil, jobErr(seam.CodeJobInvalid, "job mutation authority is unavailable")
	}
	key := mutationKey{authority: s.jobs.AuthorityID(), job: id}
	if key.authority == "" {
		return nil, jobErr(seam.CodeJobInvalid, "job mutation authority is unavailable")
	}
	commandMutations.Lock()
	entry := commandMutations.entries[key]
	if entry == nil {
		entry = &mutationEntry{token: make(chan struct{}, 1)}
		entry.token <- struct{}{}
		commandMutations.entries[key] = entry
	}
	entry.refs++
	commandMutations.Unlock()
	releaseRef := func() {
		commandMutations.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(commandMutations.entries, key)
		}
		commandMutations.Unlock()
	}
	select {
	case <-ctx.Done():
		releaseRef()
		return nil, ctx.Err()
	case <-entry.token:
	}
	owner, err := s.jobs.BeginOwnerOperation(ctx, string(id))
	if err != nil {
		entry.token <- struct{}{}
		releaseRef()
		return nil, err
	}
	var once sync.Once
	return func() { once.Do(func() { owner(); entry.token <- struct{}{}; releaseRef() }) }, nil
}

// Caller holds Store.mu. Finish the durable mutation and release the per-job
// admission before invoking potentially reentrant observers and loggers.
func (s *Store) unlockMutation(finish func()) {
	flushMutationNotices(s.detachMutation(finish))
}

// detachMutation lets an outer owner defer delivery until its own locks are
// released as well. The returned callbacks must be flushed on every path.
func (s *Store) detachMutation(finish func()) []func() {
	notices := s.notifications
	s.notifications = nil
	s.mu.Unlock()
	finish()
	return notices
}

func (s *Store) afterMutation(notice func()) { s.notifications = append(s.notifications, notice) }

func flushMutationNotices(notices []func()) {
	if len(notices) == 0 {
		return
	}
	defer flushMutationNotices(notices[1:])
	notices[0]()
}
