package conversation

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *historyIndexRead) locate(ctx context.Context, entry string) (transcriptIndexLocator, bool, error) {
	loc, found, report, err := r.pin.Locate(ctx, entry)
	r.add(report)
	return loc, found, err
}

func (r *historyIndexRead) coordinate(id seam.OpaqueID) (seam.ConversationCoordinate, error) {
	if r.root.RootInvalid {
		return seam.ConversationCoordinate{}, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: fmt.Errorf("invalid root for %s", id)}
	}
	head := r.root.Head
	if head.HeadID == "" {
		return seam.ConversationCoordinate{}, &NotFoundError{ConversationID: string(id)}
	}
	return seam.ConversationCoordinate{ConversationID: id, HeadID: seam.OpaqueID(head.HeadID), Generation: int(head.Generation), StandingAgentID: seam.OpaqueID(r.root.Owner)}, nil
}

func (r *historyIndexRead) loadGroup(ctx context.Context, meta historyIndexGroup) (historyGroup, error) {
	group := historyGroup{position: meta.Publisher.Ordinal, line: transcriptFileLine{EntryID: meta.Publisher.EntryID}}
	for i, pos := range meta.Pair {
		if pos.Ordinal == 0 {
			continue
		}
		line, err := r.line(ctx, pos)
		if err != nil {
			return group, err
		}
		group.pair[i] = line
	}
	if meta.Terminal.Ordinal != 0 {
		line, err := r.line(ctx, meta.Terminal)
		if err != nil {
			return group, err
		}
		group.line = line
	}
	if meta.Admission.Ordinal != 0 {
		line, err := r.line(ctx, meta.Admission)
		if err != nil {
			return group, err
		}
		group.admission = line
	}
	return group, nil
}

func reverseGroups(groups []historyGroup) {
	for i, j := 0, len(groups)-1; i < j; i, j = i+1, j-1 {
		groups[i], groups[j] = groups[j], groups[i]
	}
}

// searchHistory finds the first metadata entry matching a monotone predicate.
// It never decodes a canonical line.
func searchHistory(count int, at func(int) (historyIndexGroup, error), before func(historyIndexGroup) bool) (int, error) {
	lo, hi := 0, count
	for lo < hi {
		mid := lo + (hi-lo)/2
		group, err := at(mid)
		if err != nil {
			return 0, err
		}
		if before(group) {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo, nil
}
