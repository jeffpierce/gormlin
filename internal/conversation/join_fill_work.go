package conversation

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Join stubs owned by the work join agent.

// joinChildOutcomeCandidates: retained outcome sources of a child origin after
// a cursor key (provider result, conversation result, decision, ...).
func joinChildOutcomeCandidates(_ context.Context, _ seam.OpaqueID, _ string, _ int) ([]seam.ChildOutcomeSource, error) {
	return nil, joinNeeds("a child's retained outcome sources")
}

// joinWorkInvocationRegistered: whether an operation is a registered work
// invocation (first or continuation) of any origin.
func joinWorkInvocationRegistered(_ context.Context, _ seam.OpaqueID) (bool, error) {
	return false, joinNeeds("whether an operation is a registered work invocation")
}

// joinConversationResultAnchor: the accepted invocation of this origin that
// precedes a later accepted operation in the same conversation, with the
// conversation sequence of both accepted frames.
func joinConversationResultAnchor(_ context.Context, _ seam.OpaqueID, _ seam.Accepted) (anchor seam.OpaqueID, anchorSequence, laterSequence int64, found bool, err error) {
	return "", 0, 0, false, joinNeeds("the accepted invocation that anchors a supplemental child result")
}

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

// readWorkOriginProducer: work-origin owner provides the producer identity and
// origin kind of a work origin id.
func readWorkOriginProducer(_ context.Context, originID seam.OpaqueID) (seam.WorkProducerIdentity, string, error) {
	return seam.WorkProducerIdentity{}, "", errors.New("join need: work-origin owner must provide producer identity for origin " + string(originID))
}
