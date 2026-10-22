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
	var prior []Turn
	if r.Transcript != nil {
		var err error
		prior, err = r.Transcript.Read(ctx, conversationID, operationID)
		if err != nil {
			return nil, err
		}
	}
	if r.Working == nil || operationID == "" {
		return prior, nil
	}
	sequence, err := r.Working.ReadWorkingTurns(ctx, conversationID, operationID)
	if err != nil {
		return nil, err
	}
	if sequence == nil {
		return prior, nil
	}
	return mergeTurns(prior, fromWorkingSequence(sequence, string(operationID), false)), nil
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
