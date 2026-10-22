package main

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (b *browserWiring) controlAnswerPalace(ctx context.Context, cmd bridge.BrowserControlEvent, result bridge.BrowserControlResult) bridge.BrowserControlResult {
	e := b.ownerEndpoint
	if e.EndpointID == "" || cmd.Endpoint.EndpointID != e.EndpointID || cmd.Endpoint.Generation != e.Generation ||
		cmd.Endpoint.PrincipalID != e.PrincipalID || cmd.Endpoint.HostID != e.HostID {
		result.Outcome, result.ErrorCode = "rejected", "answer_endpoint_mismatch"
		return result
	}
	b.mu.Lock()
	_, closed := b.closedAnswers[cmd.AnswerID]
	b.mu.Unlock()
	if closed {
		result.Outcome, result.ErrorCode = "rejected", "answer_reference_closed"
		return result
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	// The browser-answer import is its own route: it stamps its own kind and no
	// principal, so the memory it creates reads "browser import", never the prime.
	ctx = seam.WithWriter(ctx, seam.WriterStamp{Kind: seam.WriterKindBrowserImport})
	state := b.answerPalace.Run(ctx, cmd.Endpoint, cmd.AnswerID, cmd.Action == bridge.BrowserActionSaveAnswerPalace)
	result.AnswerPalace = &state
	result.Outcome = "observed"
	if cmd.Action == bridge.BrowserActionSaveAnswerPalace {
		result.Outcome = "accepted"
	}
	if state.ErrorCode != "" {
		result.Outcome, result.ErrorCode, result.Error = "rejected", state.ErrorCode, state.Error
	}
	return result
}
