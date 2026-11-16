package conversation

import (
	"context"
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type retainedWorkResultSource struct {
	Source    seam.ChildOutcomeSource
	CommandID seam.OpaqueID
}

type retainedWorkResultPage struct {
	Sources []retainedWorkResultSource
	HasMore bool
}

// scanRetainedWorkResults pages lightweight identities; full commands are
// fetched separately by CommandID from the qualified retained admission.
func (s *Store) scanRetainedWorkResults(ctx context.Context, origin seam.OpaqueID, producer seam.WorkProducerIdentity, after string, limit int) (out retainedWorkResultPage, version uint64, err error) {
	if !boundedIdentity(string(origin), 512) || !validProducerIdentity(producer) || len(after) > 600 || limit < 1 || limit > 100 {
		return out, 0, fmt.Errorf("work result: invalid discovery scope")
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
		return out, 0, fmt.Errorf("work result: transcript mutation in progress")
	}
	owned, err := loadOriginForIdentity(ctx, producer, origin)
	if err != nil {
		return out, 0, err
	}
	if owned.kind != "child" {
		return out, 0, fmt.Errorf("work result: child origin unavailable")
	}
	scope, chain, err := s.retainedDecisionScope(ctx, owned.target)
	if err != nil {
		return out, 0, err
	}
	var candidates []retainedWorkResultSource
	visit := func(conversation seam.OpaqueID) error {
		return s.scanResultPageConversation(ctx, conversation, origin, producer, owned.operationID, scope[conversation], func(item retainedWorkResultSource) error {
			if item.Source.Key <= after {
				return nil
			}
			i := sort.Search(len(candidates), func(i int) bool { return candidates[i].Source.Key >= item.Source.Key })
			if i < len(candidates) && candidates[i].Source.Key == item.Source.Key {
				return fmt.Errorf("work result: duplicate retained result receipt")
			}
			candidates = append(candidates, retainedWorkResultSource{})
			copy(candidates[i+1:], candidates[i:])
			candidates[i] = item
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
		return retainedWorkResultPage{}, 0, err
	}
	work.mu.Lock()
	current, exists := work.origins[origin]
	if !exists || current.producer != producer || current.origin.operationID != owned.operationID || current.origin.target != owned.target {
		work.mu.Unlock()
		return retainedWorkResultPage{}, 0, fmt.Errorf("work result: child owner changed during discovery")
	}
	unlock, stable := lockReplayEpoch(ctx, files, version)
	if !stable {
		work.mu.Unlock()
		return retainedWorkResultPage{}, 0, fmt.Errorf("work result: history changed during discovery")
	}
	if !hub.mu.TryLock() {
		unlock()
		work.mu.Unlock()
		return retainedWorkResultPage{}, 0, fmt.Errorf("work result: child lineage is busy")
	}
	err = verifyRetainedDecisionScopeLocked(scope, chain)
	hub.mu.Unlock()
	unlock()
	work.mu.Unlock()
	if err != nil {
		return retainedWorkResultPage{}, 0, err
	}
	out.HasMore = len(candidates) > limit
	if out.HasMore {
		candidates = candidates[:limit]
	}
	out.Sources = candidates
	return out, version, nil
}
