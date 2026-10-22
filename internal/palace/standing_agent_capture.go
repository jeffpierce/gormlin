package palace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/standingagent"
)

// CaptureStandingAgent reuses Palace's immutable instruction snapshot writer.
// The preceding View only qualifies the selected agent_def; its borrow ends
// before CaptureInstruction takes the Store lock and fences updated_at again.
func (s *Store) CaptureStandingAgent(ctx context.Context, in seam.StandingAgentCapture) (seam.StandingAgentCapturedDefinition, error) {
	var out seam.StandingAgentCapturedDefinition
	if s == nil || in.StandingAgentID == "" || !captureValid(seam.PalaceInstructionCapture{
		Database: in.Database, MemoryID: in.MemoryID, ExpectedUpdatedAt: in.ExpectedUpdatedAt,
	}) {
		return out, standingAgentReadFailure(seam.CodeProtocolUnqualified, "agent_capture_invalid")
	}
	observed, body, err := s.observeAgentDefinition(ctx, in)
	if err != nil {
		return out, err
	}
	snapshot, err := s.CaptureInstruction(ctx, seam.PalaceInstructionCapture{
		Database: in.Database, MemoryID: in.MemoryID, ExpectedUpdatedAt: in.ExpectedUpdatedAt,
	})
	if err != nil {
		return out, err
	}
	if snapshot.Subject != observed.Subject || snapshot.Content != observed.Content || snapshot.SourceUpdatedAt != in.ExpectedUpdatedAt {
		return out, standingAgentReadFailure(seam.CodeAgentUnavailable, "agent_capture_changed")
	}
	sum := sha256.Sum256([]byte(snapshot.Content))
	out = seam.StandingAgentCapturedDefinition{
		Reference: snapshot.Reference, BodyDigest: hex.EncodeToString(sum[:]), Body: *body,
	}
	if s.log != nil {
		s.log.Info("standing agent definition captured", "module", "agents", "database", in.Database,
			"memory_id", in.MemoryID, "standing_agent_id", in.StandingAgentID,
			"body_digest", out.BodyDigest, "snapshot_digest", out.Reference.Digest)
	}
	return out, nil
}

func (s *Store) observeAgentDefinition(ctx context.Context, in seam.StandingAgentCapture) (Memory, *seam.StandingAgentBody, error) {
	view, err := s.AcquireView(ctx, in.Database)
	if err != nil {
		return Memory{}, nil, err
	}
	defer view.Release()
	memory, ok := view.Memory(in.MemoryID)
	if !ok || memory.IsArchived || memory.MemoryType != "agent_def" || memory.Subject != string(in.StandingAgentID) {
		return Memory{}, nil, standingAgentReadFailure(seam.CodeAgentUnavailable, "agent_capture_source_invalid")
	}
	if memory.UpdatedAt.UTC().Format(time.RFC3339Nano) != in.ExpectedUpdatedAt {
		return Memory{}, nil, standingAgentReadFailure(seam.CodeGenerationStale, "agent_capture_stale")
	}
	count := 0
	if err := view.EachMemory(ctx, func(peer Memory) bool {
		if peer.MemoryType == "agent_def" && !peer.IsArchived && peer.Subject == memory.Subject {
			count++
		}
		return count < 2
	}); err != nil {
		return Memory{}, nil, err
	}
	if count != 1 {
		return Memory{}, nil, standingAgentReadFailure(seam.CodeAgentUnavailable, "agent_subject_ambiguous")
	}
	body, refusal := decodeStandingAgentMemory(memory)
	if refusal != nil {
		return Memory{}, nil, refusal
	}
	if err := standingagent.ValidatePalaceBody(*body); err != nil {
		return Memory{}, nil, standingAgentReadFailure(seam.CodeProtocolUnqualified, "agent_body_not_electable")
	}
	return memory, body, nil
}

var _ seam.StandingAgentCaptureStore = (*Store)(nil)
