package config

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// activeAuthority is the authority most recently opened in this process. It
// exists only so the package-level ReadActiveRevision and CheckRevision, which
// callers in other packages invoke, can reach the live
// configuration. ReadActiveRevision is called from dag and conversation.
var activeAuthority atomic.Pointer[Authority]

func liveAuthority(cause string) (*Authority, error) {
	a := activeAuthority.Load()
	if a == nil {
		return nil, configError(seam.CodePolicyUnavailable, cause, "Durable configuration is unavailable.")
	}
	return a, nil
}

// ReadActiveRevision returns the live configuration when revision is the live
// revision. No history is kept.
func ReadActiveRevision(_ context.Context, revision uint64) (Snapshot, error) {
	a, err := liveAuthority("revision_authority_unopened")
	if err != nil {
		return Snapshot{}, err
	}
	return a.revisionSnapshot(revision)
}

// ReadRevision returns the live configuration when revision is the live
// revision; an older revision is gone.
func (a *Authority) ReadRevision(_ context.Context, revision uint64) (Snapshot, error) {
	return a.revisionSnapshot(revision)
}

// CheckRevision fails with a stale-settings error unless revision is live.
func CheckRevision(_ context.Context, revision uint64) error {
	a, err := liveAuthority("revision_authority_unopened")
	if err != nil {
		return err
	}
	return a.checkRevision(revision)
}

func (a *Authority) checkRevision(revision uint64) error {
	a.mu.RLock()
	live := a.revision
	a.mu.RUnlock()
	if revision == 0 || live != revision {
		return configError(seam.CodeConfigStale, "revision_changed", "Settings changed before this request was accepted. Refresh and send a new request.")
	}
	return nil
}

// Read returns the live configuration after its consumers have observed it.
func (a *Authority) Read(ctx context.Context) (Snapshot, error) {
	snapshot, err := a.readWithConsumerErrors(ctx)
	if onlyNonBlockingConsumerErrors(err) {
		err = nil
	}
	if err != nil {
		return snapshot, err
	}
	return snapshot, nil
}

func (a *Authority) readWithConsumerErrors(ctx context.Context) (Snapshot, error) {
	if a.homes == nil {
		a.mu.RLock()
		snapshot := a.snapshotLocked()
		a.mu.RUnlock()
		err := a.projectPalaceProfiles(ctx, &snapshot, true)
		return snapshot, errors.Join(err, ctx.Err())
	}
	snapshot, err := a.activeSnapshot()
	if err != nil {
		return Snapshot{}, err
	}
	consumerErr := a.refreshConsumers(ctx, snapshot)
	profileErr := a.projectPalaceProfiles(ctx, &snapshot, true)
	return snapshot, errors.Join(withoutPalaceProfileErrors(consumerErr), profileErr, ctx.Err())
}
