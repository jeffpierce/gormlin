package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// archiveWorkLineage follows the exact retained rollover links backwards. A
// successor can receive work started by any predecessor, including one that
// has itself been archived. Broken or ambiguous links cannot prove no work.
func (s *Store) archiveWorkLineage(ctx context.Context, id seam.OpaqueID) ([]seam.OpaqueID, error) {
	var out []seam.OpaqueID
	seen := map[seam.OpaqueID]bool{}
	current := id
	var standing string
	var expected *seam.ConversationCoordinate
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if current == "" || seen[current] {
			return nil, fmt.Errorf("rollover lineage contains an empty identity or cycle at %s", current)
		}
		seen[current] = true
		files, err := s.archiveTranscriptView(current)
		if err != nil {
			return nil, fmt.Errorf("read rollover lineage at %s: %w", current, err)
		}
		retained, found, err := readArchiveRollover(ctx, files, current)
		if err != nil {
			return nil, fmt.Errorf("read rollover link at %s: %w", current, err)
		}
		var root ConversationRoot
		rootFound, err := files.ReadFact(ctx, string(current), factRoot, &root)
		if err != nil || !rootFound || root.StandingAgentID == "" {
			return nil, fmt.Errorf("read rollover owner at %s: missing or unreadable root: %v", current, err)
		}
		if standing == "" {
			standing = root.StandingAgentID
		} else if root.StandingAgentID != standing {
			return nil, fmt.Errorf("rollover lineage changes standing agent at %s", current)
		}
		if expected != nil {
			if err := archiveLineageCoordinate(files, *expected); err != nil {
				return nil, fmt.Errorf("check rollover predecessor %s: %w", current, err)
			}
		}
		out = append(out, current)
		if !found {
			return out, nil
		}
		link := retained.View
		if link.CommandID == "" || link.Phase != "committed" || link.Successor == nil || link.Successor.ConversationID != current || string(link.Successor.StandingAgentID) != standing || link.Predecessor.ConversationID == "" || string(link.Predecessor.StandingAgentID) != standing {
			return nil, fmt.Errorf("rollover link at %s has incomplete or inconsistent identity", current)
		}
		if err := archiveLineageCoordinate(files, *link.Successor); err != nil {
			return nil, fmt.Errorf("check rollover successor %s: %w", current, err)
		}
		predecessor := link.Predecessor
		expected = &predecessor
		current = predecessor.ConversationID
	}
}

// A missing link is established only after strict inspection of the entire
// transcript. A torn tail may contain the successor's sole rollover fact.
func readArchiveRollover(ctx context.Context, files *TranscriptFiles, id seam.OpaqueID) (rolloverFact, bool, error) {
	raws, err := strictRetainedRolloverFacts(ctx, files, string(id))
	if err != nil {
		return rolloverFact{}, false, err
	}
	var saved rolloverFact
	for i, raw := range raws {
		var fact rolloverFact
		if err := json.Unmarshal(raw, &fact); err != nil {
			return rolloverFact{}, false, fmt.Errorf("decode rollover fact: %w", err)
		}
		if err := validateRetainedRollover(id, fact); err != nil {
			return rolloverFact{}, false, err
		}
		if i > 0 && !reflect.DeepEqual(saved, fact) {
			return rolloverFact{}, false, fmt.Errorf("conflicting rollover facts for %s", id)
		}
		saved = fact
	}
	return saved, len(raws) > 0, nil
}

// A rollover records the exact committed heads at the boundary. A later head
// is allowed, but cannot substitute for either recorded generation.
func archiveLineageCoordinate(files *TranscriptFiles, coordinate seam.ConversationCoordinate) error {
	if coordinate.ConversationID == "" || coordinate.StandingAgentID == "" || coordinate.HeadID == "" || coordinate.Generation < 0 {
		return fmt.Errorf("rollover coordinate is incomplete")
	}
	files.mu.Lock()
	defer files.mu.Unlock()
	state, _, _, err := files.state(string(coordinate.ConversationID))
	if err != nil {
		return err
	}
	projection, err := projectCommitted(string(coordinate.ConversationID), state.ordered)
	if err != nil {
		return err
	}
	for _, head := range projection.heads {
		if head.HeadID == string(coordinate.HeadID) && head.Generation == int64(coordinate.Generation) {
			return nil
		}
	}
	return fmt.Errorf("retained transcript lacks rollover head %s at generation %d", coordinate.HeadID, coordinate.Generation)
}
