package message

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// sampleDuringTurn is the sampling hook a tool context carries. That context
// can outlive the turn (an open browser tab keeps its opening call's), so the
// hook lets go of the job, and the whole history it loaded, when ctx ends.
func (a *Authority) sampleDuringTurn(ctx context.Context, job *dispatchJob) func(context.Context, seam.MCPSamplingRequest) (seam.MCPSamplingReply, error) {
	live := &atomic.Pointer[dispatchJob]{}
	live.Store(job)
	context.AfterFunc(ctx, func() { live.Store(nil) })
	return func(call context.Context, in seam.MCPSamplingRequest) (seam.MCPSamplingReply, error) {
		turn := live.Load()
		if turn == nil {
			return seam.MCPSamplingReply{}, errors.New("The turn this server's request belongs to has ended.")
		}
		return a.sampleForTool(turn)(call, in)
	}
}

// sampleForTool runs a model request an MCP server asked for during one of
// this turn's tool calls (sampling). The agent's own route pays: the request
// is built on the turn's current request (same model, account, credential and
// lane) and goes through dispatchWithUsage like the host's own context
// summary, so admission, ceilings and usage rows are the agent's. It runs on a
// side job: the live job, blocked in its own request while the tool runs, is
// never touched. The server's text is the request's only content: no
// conversation, agent prompt, host policy or tools.
func (a *Authority) sampleForTool(job *dispatchJob) func(context.Context, seam.MCPSamplingRequest) (seam.MCPSamplingReply, error) {
	return func(ctx context.Context, in seam.MCPSamplingRequest) (seam.MCPSamplingReply, error) {
		base := job.policyOuterRequest
		if base == nil || job.provider.adapter == nil {
			return seam.MCPSamplingReply{}, errors.New("This turn has no model request in progress to run the server's request with.")
		}
		if base.Binding.ExecutionMode != seam.ExecutionModeOrdinary {
			return seam.MCPSamplingReply{}, errors.New("This conversation's model runs as a native agent, which cannot run a server's one-off request.")
		}
		req, err := samplingRequest(*base, in)
		if err != nil {
			return seam.MCPSamplingReply{}, err
		}
		side := &dispatchJob{provider: job.provider, binding: job.binding, routeModel: job.routeModel, cmd: job.cmd,
			op: job.op, acceptedAt: job.acceptedAt, queuedAt: job.queuedAt, requestedBy: in.Server}
		collector := &summarySink{}
		// The request runs outside the turn's retry loop, so its attempt events
		// name it themselves: a server's sampling request, which server asked,
		// and the revision the turn runs under (provider.NoteHTTPAttempt).
		identity := provider.DispatchIdentity{Purpose: "mcp_sampling", RequestedBy: in.Server}
		if job.op != nil {
			identity.ConfigRevision = job.op.configRevision.String()
		}
		ctx = provider.WithDispatchIdentity(ctx, identity)
		result, err := a.dispatchWithUsage(ctx, side, side.provider.adapter, req, collector)
		reply := seam.MCPSamplingReply{Model: req.Binding.VendorModelID, StopReason: result.StopReason, MaxTokens: req.MaxTokens,
			BillingLaneID: side.provider.metadata.BillingLaneID, InputTokensEstimate: contextplan.Estimate(req)}
		if n := len(side.usageAttemptIDs); n > 0 {
			reply.UsageAttemptID = side.usageAttemptIDs[n-1]
		}
		if result.Failure != nil {
			err = errors.Join(err, *result.Failure)
		}
		if err != nil {
			return reply, samplingFailure(ctx, err)
		}
		reply.Text = strings.TrimSpace(collector.text.String())
		if reply.Text == "" && result.AssistantContent != nil {
			for _, block := range result.AssistantContent.Blocks {
				if block.Type == seam.ContentBlockText {
					reply.Text += block.Text
				}
			}
		}
		reply.OutputTokensEstimate = contextplan.EstimateBytes(len(reply.Text))
		if reply.Text == "" {
			return reply, errors.New("The model returned no text for the server's request.")
		}
		return reply, nil
	}
}

// samplingFailure is the plain cause a server is told.
func samplingFailure(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return errors.New("The turn was stopped before the model answered the server's request.")
	}
	if reachedPolicyCeiling(err) {
		typed, _ := policyFailure(err)
		return errors.New("A usage ceiling holds this conversation's requests, so the server's request was not run: " + typed.Message)
	}
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.Message != "" {
		return errors.New("The model request for the server failed: " + typed.Message)
	}
	return errors.New("The model request for the server failed.")
}

// samplingRequest builds the one-off request on the turn's own request,
// keeping only its route, credential and model settings.
func samplingRequest(base seam.DispatchRequest, in seam.MCPSamplingRequest) (seam.DispatchRequest, error) {
	history, last, err := samplingTurns(in.Messages)
	if err != nil {
		return seam.DispatchRequest{}, err
	}
	req := base
	req.Purpose, req.ContextSummary, req.ContextSummaryRetry = seam.PurposeMCPSampling, "", false
	req.History = seam.Transcript{Conversation: base.History.Conversation, Entries: history}
	req.WorkingTurns, req.Continuation, req.LiveControl, req.HostTools, req.UsageObserver = nil, nil, nil, nil, nil
	req.AgentDefinition, req.Keyframe, req.Temperature, req.HostPromptAppends = nil, "", nil, nil
	req.GoalInstructions, req.SkillsIndex, req.RelatedGoalContext = "", "", nil
	req.HostGoalControlEvents, req.HostGoalControlHistory = nil, nil
	req.ContextCheckpointFact, req.ContextPreparationNoEffect = nil, nil
	req.ContextPreparationInstructions = in.SystemPrompt
	req.MaxTokens = in.MaxTokens
	if base.MaxTokens > 0 && (req.MaxTokens <= 0 || req.MaxTokens > base.MaxTokens) {
		req.MaxTokens = base.MaxTokens
	}
	req.RequestSettings = seam.CloneModelRequestSettings(base.RequestSettings)
	if req.RequestSettings != nil {
		req.RequestSettings.MaxTokens, req.RequestSettings.Temperature = req.MaxTokens, nil
	}
	req.Command = base.Command
	req.Command.Stream, req.Command.InboxBatch = true, nil
	req.Command.Input = seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: last}}}
	return req, nil
}

// samplingTurns pairs the server's messages into completed exchanges and the
// final user message the model answers. Consecutive messages of one role are
// joined; the first and last must be the user's.
func samplingTurns(messages []seam.MCPSamplingMessage) ([]seam.TranscriptEntry, string, error) {
	type group struct{ role, text string }
	var groups []group
	for _, message := range messages {
		if message.Role != "user" && message.Role != "assistant" {
			return nil, "", errors.New("A sampling message has a role other than user or assistant.")
		}
		if n := len(groups); n > 0 && groups[n-1].role == message.Role {
			groups[n-1].text += "\n\n" + message.Text
			continue
		}
		groups = append(groups, group{message.Role, message.Text})
	}
	if len(groups) == 0 || groups[0].role != "user" || groups[len(groups)-1].role != "user" {
		return nil, "", errors.New("The server's messages must start and end with the user's.")
	}
	var entries []seam.TranscriptEntry
	for i := 0; i+1 < len(groups); i += 2 {
		response := seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: groups[i+1].text}}}
		entries = append(entries, seam.TranscriptEntry{MessageID: seam.NewOpaqueID(), Outcome: seam.OutcomeCompleted,
			Input:    seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: groups[i].text}}},
			Response: &response})
	}
	return entries, groups[len(groups)-1].text, nil
}
