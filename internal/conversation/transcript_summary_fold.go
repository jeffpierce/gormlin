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
	seen      int
	firstMeta int // one-based creation fact, before any rename
	childTurn bool
	// lastFact is the index of the last line of each fact name.
	lastFact map[string]int
	// The first admission line and whether a result line came, by operation.
	admissionLine map[string]int
	closed        map[string]bool
	// Policy holds, as foldHoldFacts folds them; holdsUnread is its refusal.
	holds       map[seam.OpaqueID]bool // park id -> settled
	holdOrder   []seam.OpaqueID
	holdsUnread string
	rollovers   []json.RawMessage
}

func newSummaryFold() *summaryFold {
	return &summaryFold{lastFact: map[string]int{}, admissionLine: map[string]int{}, closed: map[string]bool{},
		holds: map[seam.OpaqueID]bool{}}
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
		case line.Fact == factMeta && f.firstMeta == 0:
			f.firstMeta = index + 1
		case line.Fact == factPolicyHold:
			f.addHold(line)
		case line.Fact == factRollover:
			f.rollovers = append(f.rollovers, append(json.RawMessage(nil), line.Value...))
		}
	case line.Kind == "admission":
		if line.Origin != nil && line.Origin.Work != nil && line.Origin.Work.OriginKind == "child" {
			f.childTurn = true
		}
		if _, admitted := f.admissionLine[line.OperationID]; !admitted {
			f.admissionLine[line.OperationID] = index
		}
	case line.Kind == "result":
		f.closed[line.OperationID] = true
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
	out := &transcriptSummary{Lines: len(state.ordered)}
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
	out.HoldsUnread = fold.holdsUnread
	for _, park := range fold.holdOrder {
		if !fold.holds[park] {
			out.OpenHolds = append(out.OpenHolds, string(park))
		}
	}
	out.Rollovers = append([]json.RawMessage(nil), fold.rollovers...)
	return out
}
