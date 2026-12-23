package main

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type hostControlWireLocation struct {
	Message int    `json:"message"`
	Block   int    `json:"block"`
	Scope   string `json:"scope"`
}

type hostControlWireFacts struct {
	CurrentExactBlocks int
	HistoryExpected    int
	HistoryExactBlocks int
	Locations          []hostControlWireLocation
}

// Observe exact separately rendered text blocks in the returned wire JSON.
// Quoted strings and nested tool results are not
// evidence that host lifecycle metadata reached an independent user block.
func inspectAnthropicGoalControlWire(req seam.DispatchRequest, body []byte) hostControlWireFacts {
	var facts hostControlWireFacts
	current := map[string]bool{}
	for _, a := range req.HostPromptAppends {
		if a.GoalControlCount > 0 {
			current[a.Text] = true
		}
	}
	if rendered := seam.HostGoalControlPrompt(req.Command.OperationID, req.HostGoalControlEvents); len(current) == 0 && rendered != "" {
		current[rendered] = true
	}
	history := map[string]bool{}
	for _, entry := range req.History.Entries {
		historyGoalControls(history, entry, req.HostGoalControlHistory[entry.OperationID])
	}
	facts.HistoryExpected = len(history)
	if len(current) == 0 && len(history) == 0 {
		return facts
	}
	var wire struct {
		Messages []struct {
			Role    string `json:"role"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &wire) != nil {
		return facts
	}
	for mi, message := range wire.Messages {
		for bi, block := range message.Content {
			if block.Type != "text" {
				continue
			}
			if message.Role != "user" {
				continue
			}
			scope := ""
			if current[block.Text] {
				facts.CurrentExactBlocks++
				scope = "current_operation"
			} else if history[block.Text] {
				facts.HistoryExactBlocks++
				scope = "historical_operation"
			}
			if scope != "" && len(facts.Locations) < 32 {
				facts.Locations = append(facts.Locations, hostControlWireLocation{
					Message: mi, Block: bi, Scope: scope})
			}
		}
	}
	return facts
}

// historyGoalControls adds the control blocks prepared for a past turn. The
// message authority has already placed the sent text in the turn's content
// and cleared its appends; its events may have gained delivery facts since.
// Only a turn with no placed block is held to its events' rendering.
func historyGoalControls(texts map[string]bool, entry seam.TranscriptEntry, events []seam.GoalControlEvent) {
	contents := []seam.Content{entry.Input}
	if entry.WorkingTurns != nil {
		contents = contents[:0]
		for _, turn := range entry.WorkingTurns.Turns {
			contents = append(contents, turn.Content)
		}
	}
	placed := false
	for _, content := range contents {
		for _, block := range content.Blocks {
			if block.HostGoalControlMetadata {
				texts[block.Text], placed = true, true
			}
		}
	}
	if rendered := seam.HostGoalControlPrompt(entry.OperationID, events); !placed && rendered != "" {
		texts[rendered] = true
	}
}
