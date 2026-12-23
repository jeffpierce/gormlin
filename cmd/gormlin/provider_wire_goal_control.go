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
	sentGoalControls(current, req.HostPromptAppends, seam.HostGoalControlPrompt(req.Command.OperationID, req.HostGoalControlEvents))
	history := map[string]bool{}
	for _, entry := range req.History.Entries {
		sentGoalControls(history, entry.HostPromptAppends, seam.HostGoalControlPrompt(entry.OperationID, req.HostGoalControlHistory[entry.OperationID]))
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

// sentGoalControls adds the control blocks a turn was sent with, or the
// rendering of its events when it was sent before blocks were kept.
func sentGoalControls(texts map[string]bool, appends []seam.HostPromptAppend, rendered string) {
	for _, a := range appends {
		if a.GoalControlCount > 0 {
			texts[a.Text] = true
		}
	}
	if seam.SentGoalControlCount(appends) == 0 && rendered != "" {
		texts[rendered] = true
	}
}
