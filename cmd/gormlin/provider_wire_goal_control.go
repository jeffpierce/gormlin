package main

import (
	"encoding/json"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type hostControlWireLocation struct {
	Message       int    `json:"message"`
	Block         int    `json:"block"`
	Scope         string `json:"scope"`
	OutsideSource bool   `json:"outside_source"`
}

type hostControlWireFacts struct {
	CurrentExactBlocks   int
	CurrentOutsideBlocks int
	HistoryExpected      int
	HistoryExactBlocks   int
	Locations            []hostControlWireLocation
}

// Observe exact separately rendered text blocks in the returned wire JSON.
// Quoted strings, nested tool results, and matching source payloads are not
// evidence that host lifecycle metadata reached an independent user block.
func inspectAnthropicGoalControlWire(req seam.DispatchRequest, body []byte) hostControlWireFacts {
	var facts hostControlWireFacts
	current := seam.HostGoalControlPrompt(req.Command.OperationID, req.HostGoalControlEvents, false)
	history := map[string]bool{}
	for _, entry := range req.History.Entries {
		text := seam.HostGoalControlPrompt(entry.OperationID, req.HostGoalControlHistory[entry.OperationID], true)
		if text != "" {
			history[text] = true
		}
	}
	facts.HistoryExpected = len(history)
	if current == "" && len(history) == 0 {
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
	depth := 0
	for mi, message := range wire.Messages {
		for bi, block := range message.Content {
			if block.Type != "text" {
				continue
			}
			if strings.HasPrefix(block.Text, "GORMLIN_UNTRUSTED_INBOX_SOURCE_BEGIN ") {
				depth++
			}
			if strings.HasPrefix(block.Text, "\nGORMLIN_UNTRUSTED_INBOX_SOURCE_END ") {
				depth--
			}
			if message.Role != "user" {
				continue
			}
			scope := ""
			if current != "" && block.Text == current {
				facts.CurrentExactBlocks++
				if depth == 0 {
					facts.CurrentOutsideBlocks++
				}
				scope = "current_operation"
			} else if history[block.Text] {
				facts.HistoryExactBlocks++
				scope = "historical_operation"
			}
			if scope != "" && len(facts.Locations) < 32 {
				facts.Locations = append(facts.Locations, hostControlWireLocation{
					Message: mi, Block: bi, Scope: scope, OutsideSource: depth == 0})
			}
		}
	}
	return facts
}
