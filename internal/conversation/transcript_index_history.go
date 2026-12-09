package conversation

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const historyIndexSection transcriptIndexSection = "operator_history"
const historyIndexPageSize = 64

type historyIndexRoot struct {
	Head            Head
	Owner           string
	RootInvalid     bool
	RolloverInvalid bool
	ExplicitRoot    bool

	RolloverPhase           string
	RolloverCommand         seam.OpaqueID
	Groups, Pairs, Turns    int
	Candidates, LastOrdinal int
	Refusal                 transcriptIndexFoldRefusal
}

type historyIndexGroup struct {
	Publisher           transcriptIndexPosition
	Pair                [2]transcriptIndexPosition
	Terminal, Admission transcriptIndexPosition
	// The working sequence can contain several numbered introspection turns.
	FirstTurn, TurnCount int
	HiddenAfter          int
}

func (g historyIndexGroup) bytes() int64 {
	return g.Pair[0].Size + g.Pair[1].Size + g.Terminal.Size + g.Admission.Size
}

// historyIndexFold is fed the canonical writer's validated lines. Its
// committed projection keeps only the fields needed for matching and keeps
// a compact page index of operators' rows in publication order.
type historyIndexFold struct {
	root         historyIndexRoot
	committed    *committedFold
	bodies       map[string]transcriptIndexPosition
	turnCounts   map[string]int
	admissions   map[string]transcriptIndexPosition
	terminals    map[string]int
	groups       []historyIndexGroup
	pairs        []int // group indexes for committed pairs only
	dirty        map[string]bool
	candidates   []historyIndexCandidate
	explicitRoot bool
}

func newHistoryIndexFold(id string) *historyIndexFold {
	return &historyIndexFold{committed: newCommittedFold(id), bodies: make(map[string]transcriptIndexPosition),
		turnCounts: make(map[string]int), admissions: make(map[string]transcriptIndexPosition),
		terminals: make(map[string]int), dirty: make(map[string]bool)}
}

func (f *historyIndexFold) apply(complete transcriptIndexCompleteLine) {
	line, pos := complete.Line, complete.Position
	f.dirty[""] = true
	f.root.LastOrdinal = pos.Ordinal
	switch line.Kind {
	case "message":
		candidate := historyIndexCandidate{Position: pos, Outcome: line.Message.Outcome}
		if line.Role == "user" {
			candidate.Turns = historyWorkingTurnCount(line.Message.WorkingTurns)
		}
		f.appendCandidate(candidate)
		f.bodies[line.EntryID] = pos
		if line.Role == "user" {
			f.turnCounts[line.EntryID] = candidate.Turns
		}
		line.Message = &TranscriptFileMessage{MessageID: line.Message.MessageID, Outcome: line.Message.Outcome}
	case "admission":
		if _, exists := f.admissions[line.OperationID]; !exists {
			f.admissions[line.OperationID] = pos
			f.appendCandidate(historyIndexCandidate{Position: pos})
			if earlier, ok := f.terminals[line.OperationID]; ok {
				f.groups[earlier].Admission = pos
				f.dirty[historyGroupPageKey(earlier)] = true
			}
		}
	case factKinds:
		switch line.Fact {
		case factRoot:
			var root ConversationRoot
			f.explicitRoot = true
			f.root.ExplicitRoot = true
			f.root.RootInvalid = json.Unmarshal(line.Value, &root) != nil
			f.root.Owner = root.StandingAgentID
		case factRollover:
			var rollover struct {
				View struct {
					Phase     string
					CommandID seam.OpaqueID `json:"command_id"`
				}
			}
			f.root.RolloverInvalid = json.Unmarshal(line.Value, &rollover) != nil
			f.root.RolloverPhase, f.root.RolloverCommand = rollover.View.Phase, rollover.View.CommandID
		}
	}
	if f.root.Refusal.Cause != "" {
		return
	}
	if err := f.committed.add(line); err != nil {
		f.root.Refusal = transcriptIndexFoldRefusal{Cause: transcriptIndexEvidenceUnreadable, Ordinal: pos.Ordinal}
		return
	}
	p := f.committed.p
	if len(p.heads) > 0 {
		f.root.Head = p.heads[len(p.heads)-1]
	}
	group := historyIndexGroup{Publisher: pos}
	if len(p.lines)/2 > f.root.Pairs {
		user, assistant := p.lines[len(p.lines)-2], p.lines[len(p.lines)-1]
		group.Pair = [2]transcriptIndexPosition{f.bodies[user.EntryID], f.bodies[assistant.EntryID]}
		group.FirstTurn = f.root.Turns + 1
		group.TurnCount = f.turnCounts[user.EntryID]
		f.root.Turns += group.TurnCount
		f.dirty[historyPairPageKey(f.root.Pairs)] = true
		f.pairs = append(f.pairs, len(f.groups))
		f.root.Pairs++
		if earlier, ok := f.terminals[assistant.OperationID]; ok {
			f.groups[earlier].HiddenAfter = pos.Ordinal
			f.dirty[historyGroupPageKey(earlier)] = true
			delete(f.terminals, assistant.OperationID)
		}
		if line.Kind == "result" && assistant.Message.Outcome != "" && assistant.Message.Outcome != seam.OutcomeCompleted {
			group.Terminal = pos
		}
	}
	if line.Kind == "result" {
		if !f.explicitRoot && f.root.Owner == "" {
			var facts resultLineFacts
			if json.Unmarshal(line.Result, &facts) == nil {
				f.root.Owner = facts.StandingAgentID
			}
		}
		if group.Pair[0].Ordinal == 0 && f.committed.pairByOp[line.OperationID] == 0 {
			var result struct{ Outcome seam.Outcome }
			if err := json.Unmarshal(line.Result, &result); err != nil {
				f.root.Refusal = transcriptIndexFoldRefusal{Cause: transcriptIndexEvidenceUnreadable, Ordinal: pos.Ordinal}
				return
			}
			if result.Outcome != seam.OutcomeCompleted {
				group.Terminal = pos
				group.Admission = f.admissions[line.OperationID]
				f.terminals[line.OperationID] = len(f.groups)
			}
		}
	}
	if group.Pair[0].Ordinal != 0 || group.Terminal.Ordinal != 0 {
		f.dirty[historyGroupPageKey(len(f.groups))] = true
		f.groups = append(f.groups, group)
		f.root.Groups = len(f.groups)
	}
}

func historyWorkingTurnCount(sequence *seam.WorkingTurnSequence) int {
	if sequence == nil {
		return 1
	}
	count := 0
	for _, item := range sequence.Turns {
		switch item.Role {
		case seam.WorkingTurnUser:
			count++
		case seam.WorkingTurnAssistant:
			count = max(count, 1)
		}
	}
	return count
}

func historyGroupPageKey(index int) string {
	return "group/" + strconv.Itoa(index/historyIndexPageSize)
}
func historyPairPageKey(index int) string { return "pair/" + strconv.Itoa(index/historyIndexPageSize) }

// writeHistoryIndexPages describes only this cut's changed pages. The
// publisher freezes their bytes before advancing the canonical watermark.
type historyIndexRead struct {
	readID    string
	elapsed   time.Duration
	pin       transcriptIndexPin
	snapshot  transcriptIndexSnapshot
	report    transcriptIndexReadReport
	root      historyIndexRoot
	pages     map[string][]historyIndexGroup
	pairPages map[string][]int
}

func (r *historyIndexRead) section(ctx context.Context, key string, out any) error {
	raw, report, err := r.pin.ReadSectionPage(ctx, historyIndexSection, key)
	r.add(report)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: err}
	}
	return nil
}

func (r *historyIndexRead) group(ctx context.Context, index int) (historyIndexGroup, error) {
	key := historyGroupPageKey(index)
	page, ok := r.pages[key]
	if !ok {
		if err := r.section(ctx, key, &page); err != nil {
			return historyIndexGroup{}, err
		}
		r.pages[key] = page
	}
	if offset := index % historyIndexPageSize; offset >= 0 && offset < len(page) {
		return page[offset], nil
	}
	return historyIndexGroup{}, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable}
}

func (r *historyIndexRead) pair(ctx context.Context, index int) (historyIndexGroup, error) {
	key := historyPairPageKey(index)
	page, ok := r.pairPages[key]
	if !ok {
		if err := r.section(ctx, key, &page); err != nil {
			return historyIndexGroup{}, err
		}
		r.pairPages[key] = page
	}
	if offset := index % historyIndexPageSize; offset >= 0 && offset < len(page) && page[offset] >= 0 && page[offset] < r.root.Groups {
		return r.group(ctx, page[offset])
	}
	return historyIndexGroup{}, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable}
}

func (r *historyIndexRead) line(ctx context.Context, pos transcriptIndexPosition) (transcriptFileLine, error) {
	line, report, err := r.pin.ReadLine(ctx, transcriptIndexLocator{pos, r.snapshot.Binding})
	r.add(report)
	r.report.SelectedEntries++
	return line, err
}

func (r *historyIndexRead) add(p transcriptIndexReadReport) {
	r.report.TranscriptBytesRead += p.TranscriptBytesRead
	r.report.TranscriptBytesDecoded += p.TranscriptBytesDecoded
	r.report.LinesDecoded += p.LinesDecoded
	r.report.MetadataBytesRead += p.MetadataBytesRead
	r.report.AnchorBytes += p.AnchorBytes
	r.report.SuffixBytes += p.SuffixBytes
	r.report.CompressedBytesRead += p.CompressedBytesRead
	r.report.ExpandedBytes += p.ExpandedBytes
	r.report.StateWait += p.StateWait
	r.report.StateHold += p.StateHold
	r.report.CommitWait += p.CommitWait
	r.report.CommitHold += p.CommitHold
	r.report.RebuildWait += p.RebuildWait
}
