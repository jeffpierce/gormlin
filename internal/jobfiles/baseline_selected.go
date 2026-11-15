package jobfiles

import "context"

// MaxSelectedBaselineWatches bounds independent in-flight selected-job refreshes,
// separately from the complete-catalog baseline budget.
const MaxSelectedBaselineWatches = 64

// BeginSelectedBaseline observes one exact job before reading it. It may block
// for retained filesystem I/O and must run in the owner's bounded I/O worker,
// outside projection locks. The returned Job and home are the only facts this
// baseline qualifies; requalify host-only obligations independently before
// TryPublish. Keep the same exact owner lease through publication and Stop.
func (s *Store) BeginSelectedBaseline(ctx context.Context, id string, lease *OwnerOperationLease) (*BaselineWatch, Job, bool, error) {
	if s == nil {
		return nil, Job{}, false, ErrStoreClosed
	}
	return s.beginSelectedBaselineWithReader(ctx, id, lease, s.readSelectedRetained)
}

func (s *Store) beginSelectedBaselineWithReader(ctx context.Context, id string, lease *OwnerOperationLease, read func(string) (Job, bool, error)) (*BaselineWatch, Job, bool, error) {
	if s == nil || ctx == nil || lease == nil {
		return nil, Job{}, false, ErrFinalizationClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, Job{}, false, err
	}
	if err := lease.TryValidate(ctx, s, id); err != nil {
		return nil, Job{}, false, err
	}
	pin, err := s.TryBeginFinalization(ctx, id)
	if err != nil {
		return nil, Job{}, false, err
	}
	r := pin.root
	if !r.mu.TryLock() {
		pin.Close()
		return nil, Job{}, false, ErrFinalizationBusy
	}
	if r.baselineSelectedCount >= MaxSelectedBaselineWatches {
		r.mu.Unlock()
		pin.Close()
		return nil, Job{}, false, ErrBaselineWatchCapacity
	}
	r.baselineSelectedCount++
	b := &BaselineWatch{root: r, entries: map[string]baselineEntry{id: {pin.watch, pin.revision}}, selectedLease: lease, release: pin.Close}
	r.mu.Unlock()
	admitted := false
	defer func() {
		if !admitted {
			b.Close()
		}
	}()
	if err = ctx.Err(); err != nil {
		return nil, Job{}, false, err
	}
	job, archived, readErr := read(id)
	if err = ctx.Err(); err != nil {
		return nil, Job{}, false, err
	}
	if err = lease.TryValidate(ctx, s, id); err != nil {
		return nil, Job{}, false, err
	}
	release, err := pin.TryCommit(ctx)
	if err != nil {
		return nil, Job{}, false, err
	}
	release()
	if readErr != nil {
		return nil, Job{}, false, readErr
	}
	admitted = true
	return b, job, archived, nil
}
