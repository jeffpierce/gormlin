package dag

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// AppendRunPublication keeps one run-artifact publication record (opaque JSON
// owned by internal/runartifacts) in the run's own job body, so published files
// and resources outlive the process that accepted them.
func (s *Store) AppendRunPublication(_ context.Context, runID seam.OpaqueID, record json.RawMessage) error {
	err := s.mutate(runID, func(r *runDoc) error {
		r.Publications = append(r.Publications, append(json.RawMessage(nil), record...))
		return nil
	})
	if err == nil {
		s.log.Debug("dag.run.publication_kept", "module", "dag", "run_id", runID, "bytes", len(record))
	}
	return err
}

// RunPublications returns the publication records kept in the run's job body,
// oldest first.
func (s *Store) RunPublications(_ context.Context, runID seam.OpaqueID) ([]json.RawMessage, error) {
	var out []json.RawMessage
	err := s.read(runID, func(r *runDoc) error {
		for _, p := range r.Publications {
			out = append(out, append(json.RawMessage(nil), p...))
		}
		return nil
	})
	return out, err
}
