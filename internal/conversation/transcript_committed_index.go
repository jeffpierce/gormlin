package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// committedIndexFold feeds the same pairing rules as the legacy projection.
// The only retained message fields are the coordinates used for matching and
// the outcome used to select a completed answer. Canonical bodies remain on disk.
type committedIndexFold struct {
	fold  *committedFold
	root  committedIndexRoot
	byOp  map[string]committedIndexOperation
	dirty map[string][]byte
}

type committedIndexRoot struct {
	Head, Base Head
	Pairs      int
	LastTurn   time.Time
	Refusal    transcriptIndexFoldRefusal
}

type committedIndexPair struct {
	Head        Head
	User        string
	Assistant   string
	Publication int
}

type committedIndexOperation struct {
	User             string
	Assistant        string
	Completed        string
	FirstPublication int
}

func committedPairKey(generation int64) string {
	return "pair/" + strconv.FormatInt(generation, 10)
}

func newCommittedIndexFold(conversationID string) *committedIndexFold {
	return &committedIndexFold{
		fold: newCommittedFold(conversationID), byOp: make(map[string]committedIndexOperation),
		dirty: map[string][]byte{"": []byte("{}")},
	}
}

var _ transcriptIndexApplier = (*committedIndexFold)(nil)

// The shared writer also preflights identity, duplicate result operations
// and the expected publication frontier before writing the canonical bytes.
func (f *committedIndexFold) PreflightAppend(ctx context.Context, c transcriptIndexCompleteLine) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.Line.Kind != "result" && (c.Line.Kind != factKinds || c.Line.Fact != factHead) {
		return nil
	}
	if f.root.Refusal.Cause != "" {
		return f.root.refusal()
	}
	return f.fold.admits(c.Line)
}

func (f *committedIndexFold) Apply(ctx context.Context, c transcriptIndexCompleteLine) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.root.Refusal.Cause != "" {
		return nil
	}
	prior := f.root
	line := c.Line
	if line.Kind == "message" {
		line = committedCandidate(c.Position, line.Message.Outcome)
		if line.Message.Outcome != "" && line.Role == "assistant" {
			if err := f.put("outcome/"+line.EntryID, line.Message.Outcome); err != nil {
				return err
			}
		}
	}
	// committedFold counts all physical lines, including facts that do not
	// publish, so its publication coordinate is the canonical ordinal.
	if err := f.fold.add(line); err != nil {
		f.root.Refusal = transcriptIndexFoldRefusal{Cause: transcriptIndexEvidenceUnreadable, Ordinal: c.Position.Ordinal}
	} else {
		p := f.fold.p
		if len(p.heads) > 0 {
			f.root.Head = p.heads[len(p.heads)-1]
			if p.heads[0].Generation == 0 {
				f.root.Base = p.heads[0]
			}
		}
		f.root.Pairs = len(p.lines) / 2
		f.root.LastTurn = f.fold.lastTurn
		if f.root.Pairs > prior.Pairs {
			pair := [2]transcriptFileLine{p.lines[len(p.lines)-2], p.lines[len(p.lines)-1]}
			if err := f.publishPair(pair, c.Position.Ordinal); err != nil {
				return err
			}
		}
	}
	if f.root != prior {
		return f.put("", f.root)
	}
	return nil
}

func committedCandidate(p transcriptIndexPosition, outcome seam.Outcome) transcriptFileLine {
	return transcriptFileLine{
		EntryID: p.EntryID, Kind: p.Kind, Role: p.Role, OperationID: p.OperationID,
		ConversationGeneration: p.Generation, At: p.At, Message: &TranscriptFileMessage{
			MessageID: p.MessageID, Generation: p.Generation, OperationID: p.OperationID,
			Role: p.Role, Outcome: outcome,
		},
	}
}

func (r committedIndexRoot) refusal() error {
	if r.Refusal.Cause == "" {
		return nil
	}
	return &transcriptIndexError{Cause: r.Refusal.Cause,
		Err: fmt.Errorf("committed transcript fold refused publication at ordinal %d", r.Refusal.Ordinal)}
}

func (f *committedIndexFold) publishPair(pair [2]transcriptFileLine, publication int) error {
	record := committedIndexPair{Head: f.root.Head, User: pair[0].EntryID, Assistant: pair[1].EntryID, Publication: publication}
	if err := f.put(committedPairKey(record.Head.Generation), record); err != nil {
		return err
	}
	for _, line := range pair {
		if err := f.put("member/"+line.EntryID, publication); err != nil {
			return err
		}
		if err := f.put("op/"+line.OperationID, f.noteOperation(line, publication)); err != nil {
			return err
		}
	}
	return nil
}

func (f *committedIndexFold) noteOperation(line transcriptFileLine, publication int) committedIndexOperation {
	op := f.byOp[line.OperationID]
	if line.Role == "user" {
		op.User = line.EntryID
	} else {
		op.Assistant = line.EntryID
		if line.OperationID != "" && op.FirstPublication == 0 {
			op.FirstPublication = publication
		}
		if line.Message.Outcome == "" || line.Message.Outcome == seam.OutcomeCompleted {
			op.Completed = line.EntryID
		}
	}
	f.byOp[line.OperationID] = op
	return op
}

func (f *committedIndexFold) put(key string, value any) error {
	raw, err := json.Marshal(value)
	if err == nil {
		f.dirty[key] = raw
	}
	return err
}

// takePages transfers only the updated pages to the shared atomic checkpoint
// publisher. Unchanged pages remain referenced at the next published cut.
func (f *committedIndexFold) takePages() map[string][]byte {
	pages := f.dirty
	f.dirty = make(map[string][]byte)
	return pages
}
