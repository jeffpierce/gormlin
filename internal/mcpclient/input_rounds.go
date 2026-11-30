package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// From protocol revision 2026-07-28 a server asks for input by ending a tool
// call with resultType "input_required" and a map of input requests; the
// client answers each and sends the call again with the answers and the
// server's opaque state. Bounds match the SDK's own loop.
const (
	maxInputRounds        = 10
	maxLoadSheddingRounds = 3
	cancelDeliveryTimeout = 10 * time.Second
)

type roundsOutcome struct {
	raw      json.RawMessage
	captured bool
	// final: what was captured is the call's own result, not an intermediate
	// input_required reply. Only a final result shows the call took effect.
	final bool
	// typedErr is the SDK's error for the last round sent, auth-classified.
	typedErr error
	// err ends the call on Gormlin's side; cause is its log word.
	err    error
	cause  string
	rounds int
	// answered is how many earlier rounds the server answered (an input
	// round, a link required): the call reached the server before this one.
	answered int
	// wire is what the last round's HTTP exchange showed (callWire).
	wire wireSnapshot
}

// callWithInputRounds sends the call and answers its input rounds until the
// server returns a complete result. Every input request gets its own receipt;
// a stopped turn cancels the open questions and the server is sent the
// protocol's cancel in one last round, whose result is discarded.
//
// ctx is the call's stop signal; send is the context each round is sent
// under, which is cancelled only once the person's answers are handed over.
func (s *runtimeSession) callWithInputRounds(ctx, send context.Context, call *trackedCall, tool string, arguments json.RawMessage) roundsOutcome {
	var responses mcp.InputResponseMap
	state, shed, linkRetries := "", 0, 0
	for round := 1; ; round++ {
		out := s.sendRound(send, call, tool, arguments, responses, state)
		out.rounds, out.answered = round, round-1
		if !out.captured && linkRetries < maxLinkRetries {
			if handled, failure, cause := s.answerLinkRequired(ctx, call, out.wire.answer, out.typedErr); handled {
				if failure != nil {
					out.err, out.cause = failure, cause
					return out
				}
				linkRetries++
				continue
			}
		}
		if !out.captured || isAuthenticationError(out.typedErr) {
			out.final = out.captured && !inputRequired(out.raw)
			return out
		}
		var pending struct {
			ResultType    string              `json:"resultType"`
			InputRequests mcp.InputRequestMap `json:"inputRequests"`
			RequestState  string              `json:"requestState"`
		}
		if err := json.Unmarshal(out.raw, &pending); err != nil {
			out.err, out.cause = errors.New("MCP server asked for input Gormlin cannot read"), "malformed_input_request"
			return out
		}
		if pending.ResultType != "input_required" {
			out.final = true
			return out
		}
		if len(pending.InputRequests) == 0 {
			if shed++; shed >= maxLoadSheddingRounds {
				out.err, out.cause = errors.New("MCP server stayed too busy to take the call"), "load_shedding_bound"
				return out
			}
		}
		if round >= maxInputRounds {
			out.err, out.cause = fmt.Errorf("MCP server asked for input more than %d times in one call", maxInputRounds-1), "input_round_bound"
			return out
		}
		unit := diag.UnitFrom(call.ctx)
		unit.Count("input_requests", int64(len(pending.InputRequests)))
		for kind, n := range inputKinds(pending.InputRequests) {
			unit.Count("input_kind_"+kind, int64(n))
		}
		answers, err := s.requests.fulfill(call, pending.InputRequests, inputRoundOrders(out.raw))
		if err != nil {
			out.err, out.cause = err, "input_request_unanswerable"
			return out
		}
		responses, state = answers, pending.RequestState
		if ctx.Err() != nil {
			s.deliverCancel(ctx, call, tool, arguments, responses, state)
			if lost := s.lostCause(); lost != "" && errors.Is(context.Cause(ctx), errSessionEnded) {
				// Nobody stopped the call: the server's session ended on its
				// own while its question was open.
				out.err, out.cause = fmt.Errorf("MCP server's session ended (%s) while its question was open", lost), "session_ended_during_input"
				return out
			}
			out.err, out.cause = errors.New("MCP call stopped while the server's question was open"), "stopped_during_input"
			return out
		}
	}
}

func (s *runtimeSession) sendRound(ctx context.Context, call *trackedCall, tool string, arguments json.RawMessage, responses mcp.InputResponseMap, state string) roundsOutcome {
	token := uuid.NewString()
	call.addToken(token)
	params := &mcp.CallToolParams{Meta: mcp.Meta{"progressToken": token}, Name: tool, Arguments: arguments,
		InputResponses: responses, RequestState: state}
	roundCtx, auth := observeAuthentication(ctx)
	roundCtx, wire := observeCallWire(roundCtx)
	_, typedErr := s.client.CallTool(roundCtx, params)
	typedErr = authenticationError(roundCtx, auth, typedErr)
	snapshot := wire.snapshot()
	snapshot.answer = s.observer.takeAnswer(token)
	raw, ok := s.observer.take(token)
	return roundsOutcome{raw: raw, captured: ok, typedErr: typedErr, wire: snapshot}
}

// deliverCancel sends the answers of a stopped round, the open questions
// answered cancel, so the server learns the person did not answer.
func (s *runtimeSession) deliverCancel(ctx context.Context, call *trackedCall, tool string, arguments json.RawMessage, responses mcp.InputResponseMap, state string) {
	cancelCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), cancelDeliveryTimeout)
	defer stop()
	out := s.sendRound(cancelCtx, call, tool, arguments, responses, state)
	// Recorded on the call's own event (call.go): the result of the cancel
	// round is discarded either way, and it is never read as the call's
	// effect: the call's event keeps effect unknown (roundsFailure).
	unit := diag.UnitFrom(call.ctx)
	if out.captured {
		unit.Set("cancel_round", "delivered")
		return
	}
	unit.Set("cancel_round", "not_delivered")
	end := classifyCallFailure(cancelCtx, out.wire, out.typedErr, s.client.ID())
	unit.Set("cancel_round_cause", end.word())
}

// fulfill answers one round's input requests together, so several questions
// are open on the card at once.
func (r *serverRequests) fulfill(call *trackedCall, requests mcp.InputRequestMap, orders map[string][]string) (mcp.InputResponseMap, error) {
	corr := forCall(call)
	responses := make(mcp.InputResponseMap, len(requests))
	var mu sync.Mutex
	var wg sync.WaitGroup
	var first error
	for id, request := range requests {
		wg.Add(1)
		go func() {
			defer wg.Done()
			response, err := r.fulfillOne(corr, id, request, orders[id])
			mu.Lock()
			defer mu.Unlock()
			if err != nil && first == nil {
				first = err
			}
			if response != nil {
				responses[id] = response
			}
		}()
	}
	wg.Wait()
	return responses, first
}

func (r *serverRequests) fulfillOne(corr *correlation, id string, request mcp.InputRequest, order []string) (mcp.InputResponse, error) {
	switch params := request.(type) {
	case *mcp.ElicitParams:
		receipt := r.receipt("elicitation", id, corr, "input_round")
		result, err := r.elicit(corr, receipt, params, order)
		if err != nil {
			// The question never reached the person; an input round has no
			// error channel, so the server is told decline.
			return &mcp.ElicitResult{Action: elicitDecline}, nil
		}
		return result, nil
	case *mcp.ListRootsParams:
		return r.rootsInRound(corr, id), nil
	case *mcp.CreateMessageWithToolsParams:
		// An input round has no error per request: a refusal ends the call
		// with its plain cause.
		return r.sample(corr, r.receipt("sampling", id, corr, "input_round"), params)
	case *mcp.CreateMessageParams:
		return r.sample(corr, r.receipt("sampling", id, corr, "input_round"), asWithTools(params))
	default:
		return nil, fmt.Errorf("the MCP server asked for an input Gormlin does not know (%T)", request)
	}
}

func inputKinds(requests mcp.InputRequestMap) map[string]int {
	kinds := map[string]int{}
	for _, request := range requests {
		switch request.(type) {
		case *mcp.ElicitParams:
			kinds["elicitation"]++
		case *mcp.ListRootsParams:
			kinds["roots"]++
		case *mcp.CreateMessageParams, *mcp.CreateMessageWithToolsParams:
			kinds["sampling"]++
		default:
			kinds["unknown"]++
		}
	}
	return kinds
}

// inputRequired reports whether a captured result asks for input, which
// makes it an intermediate reply, not the call's result.
func inputRequired(raw json.RawMessage) bool {
	var result struct {
		ResultType string `json:"resultType"`
	}
	return json.Unmarshal(raw, &result) == nil && result.ResultType == "input_required"
}
