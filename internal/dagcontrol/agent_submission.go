package dagcontrol

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Service) ReplayDAGSubmission(ctx context.Context, command seam.OpaqueID, source seam.DAGAgentSubmission) (seam.DAGMutation, bool, error) {
	return s.cfg.Store.ReplayDAGSubmission(ctx, command, source)
}
