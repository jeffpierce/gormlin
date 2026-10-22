package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const computerUseToolName = "computer_use"

type computerUseScreenshotPlan struct {
	total    int
	newest   int
	previous int
}

func (p *computerUseScreenshotPlan) keeps(index int) bool {
	return p != nil && (index == p.newest || index == p.previous)
}

type computerUseScreenshotTrim struct {
	kept         int
	omitted      int
	omittedBytes int64
}

type computerUseScreenshotScanner struct {
	ctx              context.Context
	trackScreenshots bool
	toolCalls        map[seam.OpaqueID]computerUseCall
	nextCallID       uint64
	total            int
	newestCall       uint64
	previous         int
}

type computerUseCall struct {
	name string
	id   uint64
}

// planComputerUseScreenshots indexes calls and chooses retained screenshots
// in the same chronological projection order used by imageHydrator.request.
func planComputerUseScreenshots(ctx context.Context, req seam.DispatchRequest, delivery imageDelivery) (*computerUseScreenshotPlan, error) {
	scanner := computerUseScreenshotScanner{
		ctx: ctx, trackScreenshots: delivery.supported && delivery.toolResults,
		toolCalls: make(map[seam.OpaqueID]computerUseCall), previous: -1,
	}
	for _, entry := range req.History.Entries {
		if entry.WorkingTurns != nil {
			if err := scanner.working(entry.WorkingTurns); err != nil {
				return nil, err
			}
			continue
		}
		if err := scanner.content(entry.Input, 0, "", false); err != nil {
			return nil, err
		}
		if entry.Response != nil {
			if err := scanner.content(*entry.Response, 0, "", false); err != nil {
				return nil, err
			}
		}
	}
	if req.WorkingTurns != nil {
		if err := scanner.working(req.WorkingTurns); err != nil {
			return nil, err
		}
	} else if err := scanner.content(req.Command.Input, 0, "", false); err != nil {
		return nil, err
	}
	if scanner.total == 0 {
		return nil, nil
	}
	return &computerUseScreenshotPlan{
		total: scanner.total, newest: scanner.total - 1, previous: scanner.previous,
	}, nil
}

func (s *computerUseScreenshotScanner) working(sequence *seam.WorkingTurnSequence) error {
	for _, turn := range sequence.Turns {
		if err := s.content(turn.Content, 0, "", false); err != nil {
			return err
		}
	}
	return nil
}

func (s *computerUseScreenshotScanner) content(content seam.Content, depth int, toolCallID seam.OpaqueID, inResult bool) error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	if depth > 16 {
		return &imageRefusal{reason: reasonInvalidToolResultNested,
			err: errors.New("content nesting exceeds image resolution limit")}
	}
	call := s.toolCalls[toolCallID]
	for _, block := range content.Blocks {
		if err := s.ctx.Err(); err != nil {
			return err
		}
		if block.ToolCall != nil && block.ToolCall.ID != "" {
			s.nextCallID++
			s.toolCalls[block.ToolCall.ID] = computerUseCall{name: block.ToolCall.Name, id: s.nextCallID}
		}
		if s.trackScreenshots && inResult && block.Type == seam.ContentBlockImage &&
			call.name == computerUseToolName && !block.GeneratedWithoutObject() && !isSubagentGeneratedImage(&block) {
			s.screenshot(call.id)
		}
		if block.ToolResult != nil && !mediaBlockType(block.Type) {
			if err := s.content(block.ToolResult.Content, depth+1, block.ToolResult.ToolCallID, true); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *computerUseScreenshotScanner) screenshot(callID uint64) {
	if s.total > 0 && s.newestCall == callID {
		s.previous = s.total - 1
	} else {
		s.previous = -1
	}
	s.newestCall = callID
	s.total++
}
