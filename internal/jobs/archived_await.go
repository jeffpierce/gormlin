package jobs

import (
	"context"
	"time"
)

const (
	archivedAwaitPoll = 250 * time.Millisecond
	// archivedAwaitStarts is how many warm-ups AwaitArchivedWarm starts before it stops waiting for archived jobs
	// that stay unread: a warm-up that finished and left some had nothing more it could read.
	archivedAwaitStarts = 3
)

// AwaitArchivedWarm returns when every archived command job has been read into this store's cache, so a caller
// that must see the archive (JobsForRun, a DAG run's evidence) finds it in memory instead of reading eleven thousand
// files under its own deadline. It starts the warm-up if none is running and, while one runs, only polls a flag: it
// opens no job file. unread is how many archived jobs were unread when it began; left is how many still were when
// it returned (not zero only if finished warm-ups could not read them). It returns ctx's error if ctx ends first;
// the warm-up goes on in the background either way.
func (s *Store) AwaitArchivedWarm(ctx context.Context) (unread, left int, err error) {
	if _, unread, err = s.archivedCached(ctx); err != nil || unread == 0 {
		return unread, 0, err
	}
	left = unread
	for started := 0; ; {
		if !s.archived.warming.Load() {
			if started > 0 {
				if _, left, err = s.archivedCached(ctx); err != nil || left == 0 {
					return unread, left, err
				}
			}
			if started == archivedAwaitStarts {
				return unread, left, nil
			}
			started++
			go s.WarmArchived(context.Background())
		}
		select {
		case <-ctx.Done():
			return unread, left, ctx.Err()
		case <-time.After(archivedAwaitPoll):
		}
	}
}
