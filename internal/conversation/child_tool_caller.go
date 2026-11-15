package conversation

import (
	"context"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadChildToolCaller validates the host-stamped tool context against the
// exact accepted operation; model arguments never establish caller scope.
func (s *Store) ReadChildToolCaller(ctx, lifetime context.Context, operation, standing seam.OpaqueID, origin *seam.AcceptedOrigin) (seam.Accepted, error) {
	if origin == nil {
		return seam.Accepted{}, producerUnavailable("child_caller_origin")
	}
	_, _, accepted, err := s.openQualifiedChildCaller(ctx, lifetime, operation)
	if err != nil {
		return seam.Accepted{}, err
	}
	_, actualOrigin, err := readAcceptedDispatch(ctx, operation)
	if err != nil {
		return seam.Accepted{}, err
	}
	if standing != accepted.StandingAgentID || !reflect.DeepEqual(*origin, actualOrigin) {
		return seam.Accepted{}, producerUnavailable("child_caller_context_changed")
	}
	return accepted, nil
}
