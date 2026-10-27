package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// policyParkRuntimeSources needs the accepted general settings, the working
// turn sequence of the operation and the next stream sequence of the resumed
// stream. Those live with the config, working-turn and stream groups; until the
// join supplies them a resume stops here with the missing source named.
func (s *Store) policyParkRuntimeSources(_ context.Context, operationID, streamID seam.OpaqueID, revision uint64, _ seam.PolicyParkCheckpoint) (seam.PolicyParkRuntime, error) {
	s.log.Error("conversation.policy_park.runtime_sources_missing", "module", "conversation", "operation_id", operationID,
		"stream_id", streamID, "config_revision", revision)
	return seam.PolicyParkRuntime{}, journalError(seam.CodePolicyUnavailable, "join_needs_policy_park_runtime_sources",
		"Resuming a held turn needs the accepted general settings, working turns and stream cursor from their owners.")
}
