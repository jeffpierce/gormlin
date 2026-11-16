package conversation

import (
	"context"
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type workReplayDecisionPage struct {
	Sources                []seam.ChildOutcomeSource
	HasMore                bool
	HasAdmission           bool
	HasFinishedAdmission   bool
	HasUnfinishedAdmission bool
	AdmissionUnknown       bool
}

// scanRetainedWorkDecisions returns bounded references, not full command
// bodies. Each returned command is separately qualified in the global homes.
func (s *Store) scanRetainedWorkDecisions(ctx context.Context, origin seam.OpaqueID, producer seam.WorkProducerIdentity, afterKey string, limit int) (out workReplayDecisionPage, version uint64, err error) {
	if !boundedIdentity(string(origin), 512) || !validProducerIdentity(producer) || len(afterKey) > 600 || limit < 1 || limit > 100 {
		return out, 0, fmt.Errorf("work replay: invalid decision page scope")
	}
	files, err := s.archiveFiles()
	if err != nil {
		return out, 0, err
	}
	version, idle, err := replayEpochSnapshot(ctx, files)
	if err != nil {
		return out, 0, err
	}
	if !idle {
		return out, 0, fmt.Errorf("work replay: transcript mutation is in progress")
	}
	owned, err := loadOriginForIdentity(ctx, producer, origin)
	if err != nil {
		return out, 0, err
	}
	if owned.kind != "child" || owned.target.ConversationID == "" || owned.target.StandingAgentID == "" {
		return out, 0, fmt.Errorf("work replay: child target identity is unavailable")
	}
	scope, chain, err := s.retainedDecisionScope(ctx, owned.target)
	if err != nil {
		return out, 0, err
	}
	var candidates []seam.ChildOutcomeSource
	visit := func(conversation seam.OpaqueID) error {
		return s.scanDecisionPageConversation(ctx, conversation, origin, producer, scope[conversation], &out, func(source seam.ChildOutcomeSource) error {
			if source.Key <= afterKey {
				return nil
			}
			index := sort.Search(len(candidates), func(i int) bool { return candidates[i].Key >= source.Key })
			if index < len(candidates) && candidates[index].Key == source.Key {
				return fmt.Errorf("work replay: duplicate decision receipt")
			}
			candidates = append(candidates, seam.ChildOutcomeSource{})
			copy(candidates[index+1:], candidates[index:])
			candidates[index] = source
			if len(candidates) > limit+1 {
				candidates = candidates[:limit+1]
			}
			return nil
		})
	}
	if err = walkRetainedWorkHome(ctx, files.root, false, visit); err == nil {
		err = walkRetainedWorkHome(ctx, files.archiveRoot(), true, visit)
	}
	if err != nil {
		return workReplayDecisionPage{}, 0, err
	}
	for _, candidate := range candidates {
		found, observedVersion, readErr := s.scanRetainedWorkCommand(ctx, candidate.Source.DecisionCommandID)
		if readErr != nil {
			return workReplayDecisionPage{}, 0, readErr
		}
		if observedVersion != version || !found.Found || found.Decision == nil || found.Admission != nil || found.Decision.Producer != producer ||
			found.Decision.Decision.WorkOriginID != origin || found.Decision.Decision.ReceiptID != candidate.Source.ReceiptID || found.Decision.Decision.Observation.OperationID != candidate.Source.OperationID {
			return workReplayDecisionPage{}, 0, fmt.Errorf("work replay: decision page evidence changed")
		}
	}
	unlock, stable := lockReplayEpoch(ctx, files, version)
	if !stable {
		return workReplayDecisionPage{}, 0, fmt.Errorf("work replay: decision page inventory changed")
	}
	hub.mu.Lock()
	err = verifyRetainedDecisionScopeLocked(scope, chain)
	hub.mu.Unlock()
	unlock()
	if err != nil {
		return workReplayDecisionPage{}, 0, err
	}
	out.HasMore = len(candidates) > limit
	if out.HasMore {
		candidates = candidates[:limit]
	}
	out.Sources = candidates
	return out, version, nil
}
