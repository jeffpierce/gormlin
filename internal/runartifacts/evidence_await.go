package runartifacts

import "context"

// AwaitJobHistory returns when this store's view of the retained command jobs is complete, archived jobs included
// (jobs.Store.AwaitArchivedWarm). A run's evidence lists its command jobs from that history; asking for it cold
// reads every archived job file under the caller's own deadline. unread is how many archived jobs were unread when it
// began and left how many still were when it returned. A job source that has no archive has nothing to wait for.
func (s *Store) AwaitJobHistory(ctx context.Context) (unread, left int, err error) {
	if s == nil {
		return 0, 0, nil
	}
	waiter, ok := s.jobs.(interface {
		AwaitArchivedWarm(context.Context) (int, int, error)
	})
	if !ok {
		return 0, 0, nil
	}
	return waiter.AwaitArchivedWarm(ctx)
}
