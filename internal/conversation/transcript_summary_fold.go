package conversation

import (
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// summaryFold is what a transcript summary says, taken one line at a time
// like committedFold: what it holds of the first n lines, continued over the
// lines appended after them, is what it holds of all of them. A parsed
// transcript keeps its fold (summaryOf), so the summary rewritten after an
// append folds only the appended line.
type summaryFold struct {
	seen int
	// lastFact is the index of the last line of each fact name.
	lastFact map[string]int
	// Admissions and results, by operation.
	admitted      []string
	admissionLine map[string]int
	closed        map[string]bool
	// Policy holds, as foldHoldFacts folds them; holdsUnread is its refusal.
	holds       map[seam.OpaqueID]bool // park id -> settled
	holdOrder   []seam.OpaqueID
	holdsUnread string
	// Inbox queue, as unclaimedInConversation reads it.
	queued           map[seam.OpaqueID]bool
	queueOrder       []seam.OpaqueID
	queueCounts      map[seam.OpaqueID]int
	queuePositions   map[seam.OpaqueID]int
	latestQueueEpoch map[seam.OpaqueID]seam.OpaqueID
	settled          map[seam.OpaqueID]bool
	listedBy         map[seam.OpaqueID][]string // message entries that name an item
	inboxUnread      string
	rollovers        []json.RawMessage
	discord          int
}

func newSummaryFold() *summaryFold {
	return &summaryFold{lastFact: map[string]int{}, admissionLine: map[string]int{}, closed: map[string]bool{},
		holds: map[seam.OpaqueID]bool{}, queued: map[seam.OpaqueID]bool{}, settled: map[seam.OpaqueID]bool{},
		queueCounts: map[seam.OpaqueID]int{}, queuePositions: map[seam.OpaqueID]int{},
		latestQueueEpoch: map[seam.OpaqueID]seam.OpaqueID{}, listedBy: map[seam.OpaqueID][]string{}}
}

// summaryOf is the state's summary fold through its last line. The caller
// holds the transcript lock or owns the state alone.
func (s *transcriptFileState) summaryOf() *summaryFold {
	if s.summary == nil || s.summary.seen > len(s.ordered) {
		s.summary = newSummaryFold()
	}
	for s.summary.seen < len(s.ordered) {
		s.summary.add(s.summary.seen, s.ordered[s.summary.seen])
		s.summary.seen++
	}
	return s.summary
}

func (f *summaryFold) add(index int, line transcriptFileLine) {
	switch {
	case line.Kind == factKinds:
		f.lastFact[line.Fact] = index
		switch {
		case line.Fact == factPolicyHold:
			f.addHold(line)
		case line.Fact == factInboxQueue:
			f.addQueue(index, line)
		case line.Fact == factRollover:
			f.rollovers = append(f.rollovers, append(json.RawMessage(nil), line.Value...))
		case isDiscordFact(line.Fact):
			f.discord++
		}
	case line.Kind == "admission":
		if _, admitted := f.admissionLine[line.OperationID]; !admitted {
			f.admitted = append(f.admitted, line.OperationID)
			f.admissionLine[line.OperationID] = index
		}

	case line.Kind == "result":
		f.closed[line.OperationID] = true
	case line.Kind == "message" && line.Message != nil:
		for _, item := range line.Message.InboxItems {
			f.listedBy[item.ItemID] = append(f.listedBy[item.ItemID], line.EntryID)
		}
		if line.Message.WorkingTurns != nil {
			for _, turn := range line.Message.WorkingTurns.Turns {
				for _, link := range turn.ControlLinks {
					if link.InboxItemID != "" {
						f.listedBy[link.InboxItemID] = append(f.listedBy[link.InboxItemID], line.EntryID)
					}
				}
			}
		}
	}
}

func (f *summaryFold) inboxFault(cause string) {
	if f.inboxUnread == "" {
		f.inboxUnread = cause
	}
}

func (f *summaryFold) addQueue(index int, line transcriptFileLine) {
	var q inboxQueueLine
	if err := json.Unmarshal(line.Value, &q); err != nil {
		f.inboxFault(fmt.Sprintf("decode inbox_queue line %s: %v", line.EntryID, err))
		return
	}
	if q.Op == inboxLineSettle {
		f.settled[q.ItemID] = true
	} else if q.Item != nil {
		f.queueCounts[q.ItemID]++
		if !f.queued[q.ItemID] {
			f.queued[q.ItemID] = true
			f.queuePositions[q.ItemID] = len(f.queueOrder)
			f.queueOrder = append(f.queueOrder, q.ItemID)
		}
		f.latestQueueEpoch[q.ItemID] = ""
		if q.Replay != nil {
			f.latestQueueEpoch[q.ItemID] = q.Replay.Epoch
		}
	}
}

// addHold folds one policy hold fact the way foldHoldFacts does; its first
// refusal stands for the rest of the transcript.
func (f *summaryFold) addHold(line transcriptFileLine) {
	if f.holdsUnread != "" {
		return
	}
	var fact policyHoldFact
	if err := json.Unmarshal(line.Value, &fact); err != nil {
		f.holdsUnread = fmt.Sprintf("decode policy hold fact: %v", err)
		return
	}
	f.foldHold(fact)
}

func (f *summaryFold) foldHold(fact policyHoldFact) {
	_, open := f.holds[fact.ParkID]
	switch fact.Kind {
	case holdFactOpened:
		if fact.Opened == nil || open {
			f.holdsUnread = fmt.Sprintf("policy hold %s has a malformed opened fact", fact.ParkID)
			return
		}
		f.holds[fact.ParkID] = false
		f.holdOrder = append(f.holdOrder, fact.ParkID)
	case holdFactRuling:
		if !open || fact.Ruling == nil {
			f.holdsUnread = fmt.Sprintf("policy hold %s has a ruling fact without its hold", fact.ParkID)
		}
	case holdFactSettled:
		if !open {
			f.holdsUnread = fmt.Sprintf("policy hold %s has a settled fact without its hold", fact.ParkID)
			return
		}
		f.holds[fact.ParkID] = true
	default:
		f.holdsUnread = fmt.Sprintf("policy hold %s has an unknown fact kind %q", fact.ParkID, fact.Kind)
	}
}

// summarizeState is the summary of a parsed transcript. Size and time are
// the caller's: they name the file the lines were read from.
func summarizeState(id string, state *transcriptFileState) *transcriptSummary {
	fold := state.summaryOf()
	out := &transcriptSummary{Version: transcriptSummaryVersion, Lines: len(state.ordered), DiscordFacts: fold.discord}
	facts, err := state.catalogOf(seam.OpaqueID(id))
	if err != nil {
		out.FactsErr = factsErrorOf(err)
	} else {
		out.Facts = &facts
	}
	var root ConversationRoot
	var meta ConversationMeta
	var choice modelChoiceFact
	found, err := readFoldedFact(id, state, factRoot, &root)
	out.Root = found && err == nil
	if out.Root {
		owner := root.StandingAgentID
		out.Owner = &owner
	}
	found, err = readFoldedFact(id, state, factMeta, &meta)
	out.Meta = found && err == nil
	found, err = readFoldedFact(id, state, modelChoiceFactName, &choice)
	out.Choice = found && err == nil
	committed := state.committedOf(id)
	if committed.err == nil && len(committed.p.heads) > 0 {
		head := committed.p.heads[len(committed.p.heads)-1]
		out.Head = &head
	}
	for _, op := range fold.admitted {
		if !fold.closed[op] {
			out.OpenAdmissions = append(out.OpenAdmissions, op)
		}
	}
	out.HoldsUnread = fold.holdsUnread
	for _, park := range fold.holdOrder {
		if !fold.holds[park] {
			out.OpenHolds = append(out.OpenHolds, string(park))
		}
	}
	out.WaitingInbox, out.InboxUnread = fold.waiting(committed)
	out.InboxQueueCounts = make(map[string]int, len(fold.queueCounts))
	for id, n := range fold.queueCounts {
		out.InboxQueueCounts[string(id)] = n
	}
	out.InboxQueuePositions = make(map[string]int, len(fold.queuePositions))
	out.InboxReplayEpochPositions = make(map[string]int)
	for id, pos := range fold.queuePositions {
		out.InboxQueuePositions[string(id)] = pos
	}
	for _, id := range fold.queueOrder {
		if epoch := fold.latestQueueEpoch[id]; epoch != "" {
			if _, exists := out.InboxReplayEpochPositions[string(epoch)]; !exists {
				out.InboxReplayEpochPositions[string(epoch)] = fold.queuePositions[id]
			}
		}
	}
	out.Rollovers = append([]json.RawMessage(nil), fold.rollovers...)
	if i, ok := fold.lastFact[wakeSequenceFact]; ok {
		out.Wake = append(json.RawMessage(nil), state.ordered[i].Value...)
	}
	return out
}

// waiting is unclaimedInConversation's answer read from the fold: queued
// items that no settle line or committed message took. A queue
// that could not be read is named so the start pass reads it and reports why.
func (f *summaryFold) waiting(committed *committedFold) ([]string, string) {
	if len(f.queueOrder) == 0 {
		return nil, ""
	}
	if f.inboxUnread != "" {
		return nil, f.inboxUnread
	}
	if committed.err != nil {
		return nil, committed.err.Error()
	}
	var out []string
	for _, id := range f.queueOrder {
		gone := f.settled[id]
		for _, entry := range f.listedBy[id] {
			gone = gone || committed.p.entries[entry]
		}
		if !gone {
			out = append(out, string(id))
		}
	}
	return out, ""
}
