package dag

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RunArtifactInfo is what run artifacts read about a DAG run job.
type RunArtifactInfo struct {
	Principal         string
	Revision          int64
	State             string // the run's state: completed, failed, cancelled and interrupted mean it ended
	CreatedAt         time.Time
	Parent            seam.ConversationCoordinate
	ParentBindingJSON string
}

// ReadRunArtifactInfo returns the owner, revision, creation time and parent
// selection of one run, from its jobs/dag/<id>.json body.
func (s *Store) ReadRunArtifactInfo(_ context.Context, runID seam.OpaqueID) (RunArtifactInfo, error) {
	var out RunArtifactInfo
	err := s.read(runID, func(r *runDoc) error {
		binding, err := json.Marshal(r.ParentBinding)
		if err != nil {
			return err
		}
		out = RunArtifactInfo{Principal: r.Principal, Revision: r.Revision, State: r.State, CreatedAt: parseTime(r.CreatedAt),
			Parent: r.Parent, ParentBindingJSON: string(binding)}
		return nil
	})
	return out, err
}
