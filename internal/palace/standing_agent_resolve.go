package palace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/standingagent"
)

// ResolveStandingAgentCapture verifies the exact Palace snapshot named by an
// election. The mutable agent_def memory is never consulted during resolution.
func (s *Store) ResolveStandingAgentCapture(ctx context.Context, source seam.StandingAgentElectedSource) (seam.StandingAgentBody, error) {
	var empty seam.StandingAgentBody
	if err := standingagent.ValidateElectedSource(source); err != nil {
		return empty, standingAgentReadFailure(seam.CodeProtocolUnqualified, "agent_election_reference_invalid")
	}
	snapshot, err := s.ResolveInstruction(ctx, source.Reference)
	if err != nil {
		if ctx.Err() != nil {
			return empty, ctx.Err()
		}
		var typed seam.TypedError
		if errors.As(err, &typed) && typed.UnderlyingCause.Type == "instruction_missing" {
			return empty, standingAgentReadFailure(seam.CodeAgentUnavailable, "agent_snapshot_missing")
		}
		return empty, err
	}
	if snapshot.Subject != string(source.StandingAgentID) {
		return empty, standingAgentReadFailure(seam.CodeAgentUnavailable, "agent_snapshot_subject_mismatch")
	}
	bodySum := sha256.Sum256([]byte(snapshot.Content))
	if hex.EncodeToString(bodySum[:]) != source.BodyDigest {
		return empty, standingAgentReadFailure(seam.CodeAgentUnavailable, "agent_snapshot_body_mismatch")
	}
	body, err := standingagent.DecodeAgentDef([]byte(snapshot.Content))
	if err != nil || standingagent.ValidatePalaceBody(body) != nil {
		return empty, standingAgentReadFailure(seam.CodeAgentUnavailable, "agent_snapshot_body_invalid")
	}
	digest, err := standingagent.PalaceDefinitionDigest(source.StandingAgentID, source.Revision, body)
	if err != nil || digest != source.DefinitionDigest {
		return empty, standingAgentReadFailure(seam.CodeAgentUnavailable, "agent_snapshot_definition_mismatch")
	}
	return body, nil
}

var _ seam.StandingAgentCapturedResolver = (*Store)(nil)
