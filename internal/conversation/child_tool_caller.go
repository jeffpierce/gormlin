package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadChildToolCaller returns the accepted operation behind a host-stamped
// tool call when the caller is a real operation of this process and the tool
// context names the same standing agent. Model arguments never establish
// caller scope.
func (s *Store) ReadChildToolCaller(ctx, lifetime context.Context, operation, standing seam.OpaqueID, origin *seam.AcceptedOrigin) (seam.Accepted, error) {
	if origin == nil {
		return seam.Accepted{}, producerUnavailable("child_caller_origin")
	}
	_, _, accepted, err := s.openQualifiedChildCaller(ctx, lifetime, operation)
	if err != nil {
		return seam.Accepted{}, err
	}
	if standing != accepted.StandingAgentID {
		return seam.Accepted{}, producerUnavailable("child_caller_context_changed")
	}
	return accepted, nil
}
