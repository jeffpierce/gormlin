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
func (s *Store) scanRetainedWorkResults(ctx context.Context, origin seam.OpaqueID, producer seam.WorkProducerIdentity, after string, limit int) (out retainedWorkResultPage, err error) {
	if !boundedIdentity(string(origin), 512) || !validProducerIdentity(producer) || len(after) > 600 || limit < 1 || limit > 100 {
		return out, fmt.Errorf("work result: invalid discovery scope")
	}
	files, err := s.archiveFiles()
	if err != nil {
		return out, err
	}
	if err = prepareWorkReplayPin(ctx, files); err != nil {
		return out, err
	}
	owned, err := loadOriginForIdentity(ctx, producer, origin)
	if err != nil {
		return out, err
	}
	if owned.kind != "child" {
		return out, fmt.Errorf("work result: child origin unavailable")
	}
	scope, _, err := s.retainedDecisionScope(ctx, owned.target)
	if err != nil {
		return out, err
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
	for i, home := range transcriptHomes(files.root) { // active, flat archive, each archive month
		if err = walkRetainedWorkHome(ctx, home, i > 0, visit); err != nil {
			break
		}
	}
	if err != nil {
		return retainedWorkResultPage{}, err
	}
	work.mu.Lock()
	current, exists := work.origins[origin]
	if !exists || current.producer != producer || current.origin.operationID != owned.operationID || current.origin.target != owned.target {
		work.mu.Unlock()
		return retainedWorkResultPage{}, fmt.Errorf("work result: child owner changed during discovery")
	}
	work.mu.Unlock()
	out.HasMore = len(candidates) > limit
	if out.HasMore {
		candidates = candidates[:limit]
	}
	out.Sources = candidates
	return out, nil
}
