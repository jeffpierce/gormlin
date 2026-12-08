package introspect

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type WorkingTurnLoader interface {
	ReadWorkingTurns(context.Context, seam.OpaqueID, seam.OpaqueID) (*seam.WorkingTurnSequence, error)
}

// LiveWorkingReader joins the retained transcript with the caller's exact
// active operation sequence. Stable operation/sequence keys replace overlaps
// without collapsing repeated identical user text.
type LiveWorkingReader struct {
	Transcript HistoryReader
	Working    WorkingTurnLoader
}

func (r LiveWorkingReader) Read(ctx context.Context, conversationID, operationID seam.OpaqueID) ([]Turn, error) {
	window, err := r.readWindow(ctx, conversationID, operationID, thinkingSelection{width: maxTurnsPerRead})
	return window.ordered(), err
}

func (r LiveWorkingReader) readWindow(ctx context.Context, id, operation seam.OpaqueID, q thinkingSelection) (thinkingWindow, error) {
	prior, err := readThinkingWindow(ctx, r.Transcript, id, operation, q)
	if err != nil || r.Working == nil || operation == "" {
		return prior, err
	}
	sequence, err := r.Working.ReadWorkingTurns(ctx, id, operation)
	if err != nil || sequence == nil {
		return prior, err
	}
	if prior.turns == nil {
		prior.turns = make(map[int]Turn)
	}
	positions := make(map[string]int, len(prior.turns))
	for n, t := range prior.turns {
		positions[t.Key] = n
	}
	active := fromWorkingSequence(sequence, string(operation), false)
	if len(q.turns) > 0 && prior.fingerprint != "" {
		live := make(map[int]Turn, len(active))
		for i, turn := range active {
			live[i+1] = turn
		}
		selected := make([]int, len(active))
		for i := range selected {
			selected[i] = i + 1
		}
		prior.liveDigest, err = thinkingDigest(live, selected, string(operation))
		if err != nil {
			return prior, err
		}
	}
	for _, t := range active {
		n, overlap := positions[t.Key]
		if !overlap {
			prior.total++
			n = prior.total
		}
		prior.turns[n] = t
		positions[t.Key] = n
	}
	return prior, nil
}

func fromWorkingSequence(sequence *seam.WorkingTurnSequence, operationID string, interrupted bool) []Turn {
	if sequence == nil || len(sequence.Turns) == 0 {
		return nil
	}
	out := make([]Turn, 0)
	var current *Turn
	flush := func() {
		if current != nil {
			out = append(out, *current)
			current = nil
		}
	}
	for _, item := range sequence.Turns {
		switch item.Role {
		case seam.WorkingTurnUser:
			flush()
			current = &Turn{Key: fmt.Sprintf("%s/%d", operationID, item.Sequence), Input: item.Content, Interrupted: interrupted}
		case seam.WorkingTurnAssistant:
			if current == nil {
				current = &Turn{Key: fmt.Sprintf("%s/%d", operationID, item.Sequence), Input: seam.TextContent("(no user prompt)"), Interrupted: interrupted}
			}
			if current.Response == nil {
				current.Response = &seam.Content{}
			}
			current.Response.Blocks = append(current.Response.Blocks, item.Content.Blocks...)
		}
	}
	flush()
	return out
}

func mergeTurns(prior, current []Turn) []Turn {
	positions := make(map[string]int, len(prior))
	out := append([]Turn(nil), prior...)
	for i, turn := range out {
		if turn.Key != "" {
			positions[turn.Key] = i
		}
	}
	for _, turn := range current {
		if index, ok := positions[turn.Key]; ok && turn.Key != "" {
			out[index] = turn
			continue
		}
		if turn.Key != "" {
			positions[turn.Key] = len(out)
		}
		out = append(out, turn)
	}
	return out
}
