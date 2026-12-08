package conversation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *historyIndexRead) transcriptEntry(ctx context.Context, group historyIndexGroup) (seam.TranscriptEntry, error) {
	var messages []Message
	for _, pos := range group.Pair {
		line, err := r.line(ctx, pos)
		if err != nil {
			return seam.TranscriptEntry{}, err
		}
		messages = append(messages, sharedMessage(line.Message))
	}
	projected, err := transcriptToSeam(Transcript{Messages: messages})
	if err != nil {
		return seam.TranscriptEntry{}, err
	}
	return projected.Entries[0], nil
}

// ReadDiagnosticTranscriptPage gets committed entries below an exclusive
// generation. The result is in the same causal order as TranscriptPage.
func (s *Store) ReadDiagnosticTranscriptPage(ctx context.Context, id seam.OpaqueID, beforeGeneration int) (out seam.Transcript, older int, err error) {
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return out, 0, err
	}
	read, finish, err := openHistoryIndex(ctx, files, string(id), "bridge_transcript", "page", transcriptIndexTolerant)
	defer func() { finish(&err, historyCursor{}) }()
	if err != nil {
		return out, 0, err
	}
	coord, err := read.coordinate(id)
	if err != nil {
		return out, 0, err
	}
	out.Conversation = seam.Conversation{ConversationID: id, StandingAgentID: coord.StandingAgentID, HeadID: coord.HeadID, Generation: coord.Generation}
	out.Entries = make([]seam.TranscriptEntry, 0)
	end := read.root.Pairs
	if beforeGeneration > 0 {
		end, err = searchHistory(end, func(i int) (historyIndexGroup, error) { return read.pair(ctx, i) },
			func(g historyIndexGroup) bool { return g.Pair[0].Generation < int64(beforeGeneration) })
		if err != nil {
			return out, 0, err
		}
	}
	var raw int64
	for i := end - 1; i >= 0; i-- {
		group, err := read.pair(ctx, i)
		if err != nil {
			return out, 0, err
		}
		size := group.Pair[0].Size + group.Pair[1].Size
		if len(out.Entries) > 0 && (len(out.Entries) == historyLimit(ctx) || size > historySelectBytes-raw) {
			older = out.Entries[len(out.Entries)-1].ConversationGeneration
			break
		}
		entry, err := read.transcriptEntry(ctx, group)
		if err != nil {
			return out, 0, err
		}
		out.Entries = append(out.Entries, entry)
		raw += size
	}
	for i, j := 0, len(out.Entries)-1; i < j; i, j = i+1, j-1 {
		out.Entries[i], out.Entries[j] = out.Entries[j], out.Entries[i]
	}
	return out, older, nil
}

// ReadDiagnosticThinking reads only the retained pairs containing the
// requested absolute turns, or an index window of the requested width.
// Each map key is the first turn backed by the corresponding pair.
func (s *Store) ReadDiagnosticThinking(ctx context.Context, id seam.OpaqueID, operation seam.OpaqueID, turns []int, before, width, skip int) (entries map[int]seam.TranscriptEntry, total, activeStart, activeCount int, fingerprint string, err error) {
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return nil, 0, 0, 0, "", err
	}
	reason := "turns"
	if len(turns) == 0 {
		reason = "index"
	}
	read, finish, err := openHistoryIndex(ctx, files, string(id), "introspect_thinking", reason, transcriptIndexTolerant)
	defer func() { finish(&err, historyCursor{}) }()
	if err != nil {
		return nil, 0, 0, 0, "", err
	}
	total = read.root.Turns
	if operation != "" {
		activeStart, activeCount, err = read.activeTurnRange(ctx, string(operation))
		if err != nil {
			return nil, 0, 0, 0, "", err
		}
	}
	entries = make(map[int]seam.TranscriptEntry)
	if activeCount > 0 {
		// The live sequence replaces retained turns by their stable keys.
		// Load only the overlapping publication so even added or removed
		// turns are stitched at the positions the reader observed.
		index, err := searchHistory(read.root.Pairs, func(i int) (historyIndexGroup, error) { return read.pair(ctx, i) },
			func(g historyIndexGroup) bool { return g.FirstTurn+g.TurnCount <= activeStart })
		if err != nil {
			return nil, 0, 0, 0, "", err
		}
		group, err := read.pair(ctx, index)
		if err != nil {
			return nil, 0, 0, 0, "", err
		}
		entry, err := read.transcriptEntry(ctx, group)
		if err != nil {
			return nil, 0, 0, 0, "", err
		}
		entries[activeStart] = entry
	}
	if len(turns) == 0 && width > 0 {
		if before == 0 {
			before = total + 1
		}
		for turn := max(before-width, 1); turn < before && turn <= total; turn++ {
			turns = append(turns, turn)
		}
	}
	hash := sha256.New()
	encoder := json.NewEncoder(hash)
	if err := encoder.Encode(read.snapshot.Binding.Identity); err != nil {
		return nil, 0, 0, 0, "", err
	}
	for at, n := range turns {
		if n < 1 || n > total {
			if err := encoder.Encode(n); err != nil {
				return nil, 0, 0, 0, "", err
			}
			continue
		}
		i, err := searchHistory(read.root.Pairs, func(i int) (historyIndexGroup, error) { return read.pair(ctx, i) },
			func(g historyIndexGroup) bool { return g.FirstTurn+g.TurnCount <= n })
		if err != nil {
			return nil, 0, 0, 0, "", err
		}
		if i == read.root.Pairs {
			return nil, 0, 0, 0, "", fmt.Errorf("missing indexed introspection turn %d", n)
		}
		group, err := read.pair(ctx, i)
		if err != nil {
			return nil, 0, 0, 0, "", err
		}
		if err := encoder.Encode([2][sha256.Size]byte{group.Pair[0].SHA256, group.Pair[1].SHA256}); err != nil {
			return nil, 0, 0, 0, "", err
		}
		if at < skip {
			continue
		}
		if _, exists := entries[group.FirstTurn]; exists {
			continue
		}
		entry, err := read.transcriptEntry(ctx, group)
		if err != nil {
			return nil, 0, 0, 0, "", err
		}
		entries[group.FirstTurn] = entry
	}
	return entries, total, activeStart, activeCount, hex.EncodeToString(hash.Sum(nil)), nil
}

func (r *historyIndexRead) activeTurnRange(ctx context.Context, operation string) (first, count int, err error) {
	var generation int64
	report, err := r.pin.Iterate(ctx, transcriptIndexQuery{Posting: transcriptIndexByOperation, Key: operation, NewestFirst: true}, func(loc transcriptIndexLocator) (bool, error) {
		if loc.Kind == "message" && loc.Role == "assistant" {
			generation = loc.Generation
			return false, nil
		}
		return true, nil
	})
	r.add(report)
	if err != nil || generation == 0 {
		return 0, 0, err
	}
	i, err := searchHistory(r.root.Pairs, func(i int) (historyIndexGroup, error) { return r.pair(ctx, i) },
		func(g historyIndexGroup) bool { return g.Pair[1].Generation < generation })
	if err != nil || i == r.root.Pairs {
		return 0, 0, err
	}
	group, err := r.pair(ctx, i)
	if err != nil {
		return 0, 0, err
	}
	if group.Pair[1].Generation == generation && group.Pair[1].OperationID == operation {
		return group.FirstTurn, group.TurnCount, nil
	}
	return 0, 0, nil
}
