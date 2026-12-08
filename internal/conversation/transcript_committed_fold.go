package conversation

import (
	"encoding/json"
	"fmt"
	"time"
)

// committedFold is projectCommitted taken one line at a time. The projection
// is a left fold over the transcript's lines: a result commits only bodies
// that precede it, and the first refused line ends it. So the fold of the
// first n lines, continued over lines appended after them, is the projection
// of all of them. A parsed transcript keeps its fold (committedOf), and a read
// after an append folds only the appended lines.
type committedFold struct {
	conversationID string
	p              committedTranscript
	bodies         transcriptBodyIndex
	seen           int            // lines folded
	pairLines      []int          // publication line for each committed pair
	pairByOp       map[string]int // operation id to publication line
	// lastTurn is the newest turn line folded: a result, an admission, or a
	// message a result committed (Activity).
	lastTurn time.Time
	err      error // the projection's refusal; later lines change nothing
}

func newCommittedFold(conversationID string) *committedFold {
	return &committedFold{conversationID: conversationID, p: committedTranscript{entries: map[string]bool{}}, pairByOp: make(map[string]int),
		bodies: transcriptBodyIndex{assistants: map[string][]transcriptFileLine{}, users: map[int64][]transcriptFileLine{}, byMessageID: map[string][]transcriptFileLine{}}}
}

func (f *committedFold) add(line transcriptFileLine) error {
	if f.err != nil {
		return f.err
	}
	f.seen++
	f.err = f.step(line)
	return f.err
}

// admits reports whether line could be folded next, and changes nothing
// either way. An append asks this of the one new result or head line before it
// writes it, so it costs that line, not a fold of the whole transcript.
//
// Only result and head-fact lines are tried: they add no bodies, so what a
// failed or tried step can have touched is the pairs, heads and turn time,
// which are put back. A fold that already refused a line refuses every line
// with that refusal, as add does.
func (f *committedFold) admits(line transcriptFileLine) error {
	if f.err != nil {
		return f.err
	}
	seen, lines, heads, lastTurn := f.seen, len(f.p.lines), len(f.p.heads), f.lastTurn
	err := f.add(line)
	for _, committed := range f.p.lines[lines:] {
		delete(f.p.entries, committed.EntryID)
		if f.pairByOp[committed.OperationID] > seen {
			delete(f.pairByOp, committed.OperationID)
		}
	}
	f.p.lines, f.p.heads = f.p.lines[:lines], f.p.heads[:heads]
	f.pairLines = f.pairLines[:lines/2]
	f.seen, f.lastTurn, f.err = seen, lastTurn, nil
	return err
}

func (f *committedFold) noteTurn(at time.Time) {
	if at.After(f.lastTurn) {
		f.lastTurn = at
	}
}

func (f *committedFold) commit(head Head, pair [2]transcriptFileLine) error {
	before := len(f.p.lines)
	if err := f.p.addPair(head, pair); err != nil {
		return err
	}
	if len(f.p.lines) > before {
		f.pairLines = append(f.pairLines, f.seen)
		if operation := pair[1].OperationID; operation != "" && f.pairByOp[operation] == 0 {
			f.pairByOp[operation] = f.seen
		}
	}
	f.noteTurn(pair[0].At)
	f.noteTurn(pair[1].At)
	return nil
}

func (f *committedFold) step(line transcriptFileLine) error {
	conversationID, p, bodies := f.conversationID, &f.p, f.bodies
	switch {
	case line.Kind == "message":
		if line.Role == "assistant" {
			bodies.assistants[line.OperationID] = append(bodies.assistants[line.OperationID], line)
			bodies.byMessageID[line.Message.MessageID] = append(bodies.byMessageID[line.Message.MessageID], line)
		} else {
			bodies.users[line.ConversationGeneration] = append(bodies.users[line.ConversationGeneration], line)
		}
	case line.Kind == "admission":
		f.noteTurn(line.At)
	case line.Kind == "result":
		f.noteTurn(line.At)
		var r commitCoordinates
		if err := json.Unmarshal(line.Result, &r); err != nil {
			return fmt.Errorf("decode result %s commit coordinates: %w", line.EntryID, err)
		}
		if r.ConversationID != "" && r.ConversationID != conversationID || r.OperationID != "" && r.OperationID != line.OperationID {
			return fmt.Errorf("result %s has conflicting operation or conversation coordinates", line.EntryID)
		}
		if r.HeadID == "" {
			return nil
		} // historical terminal-only observation
		if r.Generation != nil && line.ConversationGeneration != 0 && *r.Generation != line.ConversationGeneration {
			return fmt.Errorf("result %s has conflicting generation coordinates", line.EntryID)
		}
		if r.Generation == nil && line.ConversationGeneration != 0 {
			generation := line.ConversationGeneration
			r.Generation = &generation
		}
		pair, found, err := resultPair(bodies, line, r)
		if err != nil {
			return err
		}
		if found {
			return f.commit(makeHead(conversationID, r.HeadID, pair[1].ConversationGeneration, pair[1].Message.MessageID, line.At), pair)
		} else if len(p.heads) == 0 && (r.Generation == nil || *r.Generation == 0) {
			p.heads = append(p.heads, makeHead(conversationID, r.HeadID, 0, "", line.At))
		} else if r.Generation != nil && *r.Generation > p.generation() {
			return fmt.Errorf("result %s advances to generation %d without its exact message pair", line.EntryID, *r.Generation)
		}
	case line.Kind == factKinds && line.Fact == factHead:
		var head Head
		if err := json.Unmarshal(line.Value, &head); err != nil {
			return err
		}
		if head.ConversationID != conversationID || head.HeadID == "" || head.Generation < 0 {
			return fmt.Errorf("invalid conversation head fact %s", line.EntryID)
		}
		if head.Generation == 0 {
			if len(p.heads) == 0 {
				p.heads = append(p.heads, head)
			}
			return nil
		}
		// Result-derived heads win even when the trailing head fact was never
		// written. An old fact must not move a freshly committed head backward.
		if head.Generation <= p.generation() {
			return nil
		}
		pair, found, err := headPair(bodies, head)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("head %s lacks its exact retained pair", head.HeadID)
		}
		return f.commit(head, pair)
	}
	return nil
}

// committedOf is the state's projection folded through its last line. The
// caller holds the transcript lock, under which lines are only appended; a
// state loaded again from disk is a new state with no fold.
func (s *transcriptFileState) committedOf(conversationID string) *committedFold {
	if s.committed == nil || s.committed.conversationID != conversationID || s.committed.seen > len(s.ordered) {
		s.committed = newCommittedFold(conversationID)
	}
	for s.committed.err == nil && s.committed.seen < len(s.ordered) {
		s.committed.add(s.ordered[s.committed.seen])
	}
	return s.committed
}

// keptCommitted is projectCommitted(conversationID, state.ordered) taken from
// the state's kept fold: only the lines appended since the last read are
// folded, not the whole transcript again. A child-result archive check spent
// 681 ms refolding the main chat (468 MB) under its lock at 10:41 PT on
// 2026-12-08 (gormlin_bugs:654). The caller holds the conversation's state
// lock and only reads the projection.
func keptCommitted(state *transcriptFileState, conversationID string) (committedTranscript, error) {
	fold := state.committedOf(conversationID)
	return fold.p, fold.err
}
