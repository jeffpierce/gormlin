package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type historyIndexCandidate struct {
	Position transcriptIndexPosition
	Outcome  seam.Outcome
	Turns    int
}

func candidatePageKey(index int) string {
	return "candidate/" + strconv.Itoa(index/historyIndexPageSize)
}

func (f *historyIndexFold) appendCandidate(candidate historyIndexCandidate) {
	f.dirty[candidatePageKey(len(f.candidates))] = true
	f.candidates = append(f.candidates, candidate)
	f.root.Candidates = len(f.candidates)
}

// restoreHistoryIndexFold rehydrates the continuation from sidecar metadata.
// Runtime page readers never load these checkpoint-only candidate pages.
func restoreHistoryIndexFold(ctx context.Context, read *historyIndexRead) (*historyIndexFold, error) {
	f := newHistoryIndexFold(read.snapshot.Binding.Identity.ConversationID)
	f.root = read.root
	f.explicitRoot = f.root.ExplicitRoot
	for i := 0; i < f.root.Candidates; i += historyIndexPageSize {
		var page []historyIndexCandidate
		if err := read.section(ctx, candidatePageKey(i), &page); err != nil {
			return nil, err
		}
		if len(page) != min(historyIndexPageSize, f.root.Candidates-i) {
			return nil, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable}
		}
		for _, candidate := range page {
			pos := candidate.Position
			if pos.Kind == "admission" {
				f.admissions[pos.OperationID] = pos
				continue
			}
			f.bodies[pos.EntryID] = pos
			f.turnCounts[pos.EntryID] = candidate.Turns
			line := transcriptFileLine{Kind: "message", EntryID: pos.EntryID, OperationID: pos.OperationID, Role: pos.Role,
				ConversationGeneration: pos.Generation, At: pos.At, Message: &TranscriptFileMessage{MessageID: pos.MessageID, Outcome: candidate.Outcome}}
			if err := f.committed.step(line); err != nil {
				return nil, err
			}
		}
		f.candidates = append(f.candidates, page...)
	}
	for i := 0; i < f.root.Groups; i++ {
		group, err := read.group(ctx, i)
		if err != nil {
			return nil, err
		}
		f.groups = append(f.groups, group)
		if group.Pair[0].Ordinal != 0 {
			f.pairs = append(f.pairs, i)
			for _, pos := range group.Pair {
				f.committed.p.entries[pos.EntryID] = true
				f.committed.p.lines = append(f.committed.p.lines, transcriptFileLine{EntryID: pos.EntryID})
			}
			op := group.Pair[1].OperationID
			if op != "" && f.committed.pairByOp[op] == 0 {
				f.committed.pairByOp[op] = group.Publisher.Ordinal
			}
		} else if group.HiddenAfter == 0 {
			f.terminals[group.Publisher.OperationID] = i
		}
	}
	if len(f.pairs) != f.root.Pairs || f.root.LastOrdinal != read.snapshot.Binding.LastOrdinal {
		return nil, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable}
	}
	if f.root.Head.HeadID != "" {
		f.committed.p.heads = append(f.committed.p.heads, f.root.Head)
	}
	f.committed.seen = f.root.LastOrdinal
	return f, nil
}

func (f *historyIndexFold) writeHistoryIndexPages(write func(key string, body []byte) error) error {
	put := func(key string, value any) error {
		if !f.dirty[key] {
			return nil
		}
		body, err := json.Marshal(value)
		if err != nil {
			return err
		}
		return write(key, body)
	}
	if err := put("", f.root); err != nil {
		return err
	}
	for key := range f.dirty {
		if key == "" {
			continue
		}
		var page int
		if _, err := fmt.Sscanf(key, "group/%d", &page); err == nil {
			start := page * historyIndexPageSize
			if err := put(key, f.groups[start:min(start+historyIndexPageSize, len(f.groups))]); err != nil {
				return err
			}
		} else if _, err := fmt.Sscanf(key, "pair/%d", &page); err == nil {
			start := page * historyIndexPageSize
			if err := put(key, f.pairs[start:min(start+historyIndexPageSize, len(f.pairs))]); err != nil {
				return err
			}
		} else if _, err := fmt.Sscanf(key, "candidate/%d", &page); err == nil {
			start := page * historyIndexPageSize
			if err := put(key, f.candidates[start:min(start+historyIndexPageSize, len(f.candidates))]); err != nil {
				return err
			}
		}
	}
	return nil
}

// Mark the pending pages durable only after the enclosing checkpoint commits.
func (f *historyIndexFold) historyIndexPagesPublished() { clear(f.dirty) }
