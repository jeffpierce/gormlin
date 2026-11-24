package dag

import "github.com/jeffpierce/gormlin/internal/seam"

// PendingRetryKeys reads one exact active run without loading the DAG registry.
func (s *Store) PendingRetryKeys(runID seam.OpaqueID) ([]QueuedRetryKey, error) {
	run, _, err := s.exactRun(runID)
	if err != nil {
		return nil, err
	}
	return queuedRetryKeys(run), nil
}

// PublishedRetryKeys reads the committed registry projection during discovery.
// Execution requalifies the exact active envelope before acting on these keys.
func (s *Store) PublishedRetryKeys(runID seam.OpaqueID) (keys []QueuedRetryKey, err error) {
	err = s.read(runID, func(run *runDoc) error {
		keys = queuedRetryKeys(run)
		return nil
	})
	return keys, err
}

func queuedRetryKeys(run *runDoc) []QueuedRetryKey {
	var keys []QueuedRetryKey
	for _, task := range run.Tasks {
		if q := task.QueuedRetry; q != nil && q.Blocked == "" {
			keys = append(keys, QueuedRetryKey{RunID: run.RunID, TaskID: task.ID, CommandID: q.CommandID})
		}
	}
	return keys
}
