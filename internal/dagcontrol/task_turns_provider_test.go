package dagcontrol_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/continuationpolicy"
	"github.com/jeffpierce/gormlin/internal/provider/openai"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// reply is what the scripted model answers one request with.
type reply struct {
	text  string
	calls []seam.ToolCall
	fail  *seam.TypedError
	// wait blocks the request until it is closed or the turn is stopped.
	wait chan struct{}
	// deaf answers although the turn was stopped while it waited.
	deaf bool
	// limited answers 429 and asks for this pause.
	limited time.Duration
}

func call(name, args string) seam.ToolCall {
	return seam.ToolCall{ID: seam.NewOpaqueID(), Name: name, Arguments: json.RawMessage(args)}
}

func complete(report string) seam.ToolCall {
	raw, _ := json.Marshal(map[string]string{"report": report})
	return call(seam.TaskCompleteTool, string(raw))
}

// turnSeen is one worker turn as the provider saw it.
type turnSeen struct {
	key          string // the task the conversation works on
	conversation seam.OpaqueID
	input        string
	history      string // what the person and the host had said before this turn
	origin       *seam.AcceptedOrigin
	tools        []string
	model        string
	session      string // the native thread the turn went to
}

type scriptedProvider struct {
	mu     sync.Mutex
	native bool
	script map[string][]reply // task key -> one reply per request, in order
	keys   map[seam.OpaqueID]string
	turns  []turnSeen
	added  map[string]string               // task key -> what its latest request had beyond the turn's input
	last   map[seam.OpaqueID]seam.OpaqueID // conversation -> message of its running turn
	onTurn func(turnSeen)
	handed map[string]int // task key -> requests whose handoff the host has finished with
}

func (p *scriptedProvider) BindingID() seam.OpaqueID { return "" }

func (p *scriptedProvider) Dispatch(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	conversation := req.Command.ConversationID
	input := ""
	for _, b := range req.Command.Input.Blocks {
		input += b.Text
	}
	p.mu.Lock()
	key, known := p.keys[conversation]
	if !known {
		for name := range p.script {
			if strings.Contains(input, "BRIEF "+name+".") {
				key = name
			}
		}
		p.keys[conversation] = key
	}
	var seen *turnSeen
	if p.last[conversation] != req.Command.MessageID {
		p.last[conversation] = req.Command.MessageID
		turn := turnSeen{key: key, conversation: conversation, input: input, history: saidBefore(req.History), origin: req.Command.Origin, model: req.Binding.VendorModelID}
		if req.HostTools != nil {
			for _, def := range req.HostTools.Definitions {
				turn.tools = append(turn.tools, def.Name)
			}
		}
		if c := req.Continuation; c != nil && c.Decision.Mode == seam.ContinuationResume && c.Decision.Session != nil {
			turn.session = c.Decision.Session.ProviderSessionID
		}
		p.turns = append(p.turns, turn)
		seen = &turn
	}
	if req.WorkingTurns != nil {
		var added strings.Builder
		for _, turn := range req.WorkingTurns.Turns {
			for _, b := range turn.Content.Blocks {
				added.WriteString(fmt.Sprint(b.Text, b.ToolResult))
			}
		}
		if p.added == nil {
			p.added = map[string]string{}
		}
		p.added[key] = added.String()
	}
	next := reply{text: "nothing scripted"}
	if queue := p.script[key]; len(queue) > 0 {
		next, p.script[key] = queue[0], queue[1:]
	}
	onTurn := p.onTurn
	p.mu.Unlock()
	if seen != nil && onTurn != nil {
		onTurn(*seen)
	}
	if err := leaves(ctx, req.UsageObserver); err != nil {
		return seam.DispatchOutcome{Started: new(bool)}, err
	}
	if next.limited != 0 {
		status, pause := http.StatusTooManyRequests, next.limited.Milliseconds()
		return seam.DispatchOutcome{Evidence: []seam.Evidence{{Source: "openai.responses", ProviderStatus: strconv.Itoa(status), RetryAfterMS: &pause}}}, &openai.HTTPError{Code: status, Message: "too many requests"}
	}
	if next.fail == nil {
		seam.ObserveProviderHandoff(ctx, req.UsageObserver) // as an adapter does once the provider took the request
		p.mu.Lock()
		if p.handed == nil {
			p.handed = map[string]int{}
		}
		p.handed[key]++
		p.mu.Unlock()
	}
	if next.wait != nil {
		select {
		case <-next.wait:
		case <-ctx.Done():
			if !next.deaf {
				return seam.DispatchOutcome{}, ctx.Err()
			}
		}
	}
	if next.fail != nil {
		return seam.DispatchOutcome{Failure: next.fail}, *next.fail
	}
	sequence := int64(0)
	emit := func(ev seam.StreamEvent) error {
		ev.Sequence, ev.MessageID = sequence, req.Command.MessageID
		sequence++
		return sink.Emit(ev)
	}
	out := seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted, StopReason: seam.StopReasonEndTurn}
	if p.native {
		session := seam.ProviderSession{ProviderSessionID: "thread-" + string(seam.NewOpaqueID()), ProviderTurnID: string(req.Command.MessageID)}
		if c := req.Continuation; c.Decision.Mode == seam.ContinuationResume && c.Decision.Session != nil {
			session.ProviderSessionID = c.Decision.Session.ProviderSessionID
		}
		standing := req.Continuation.StandingInstructions
		session.StandingInstructions = &standing
		if err := req.Continuation.BeforeTurn(ctx, req.Continuation.Decision, session); err != nil {
			return out, err
		}
		if err := req.Continuation.ObserveTurn(ctx, session); err != nil {
			return out, err
		}
		decision := req.Continuation.Decision
		out.Continuation, out.ProviderSession = &decision, &session
		// A native agent runs the host's tools itself and ends its own turn.
		for _, c := range next.calls {
			c := c
			if err := emit(seam.StreamEvent{EventType: seam.StreamToolStarted, ToolEvent: &seam.ToolStreamPayload{ToolCallID: c.ID, Name: c.Name, Arguments: c.Arguments},
				Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse, ToolCall: &c}}}}); err != nil {
				return out, err
			}
			result, err := req.HostTools.Execute(ctx, c)
			if err != nil {
				return out, err
			}
			if err := emit(seam.StreamEvent{EventType: seam.StreamToolCompleted, ToolEvent: &seam.ToolStreamPayload{ToolCallID: c.ID, Result: &result},
				Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolResult, ToolResult: &result}}}}); err != nil {
				return out, err
			}
		}
		if next.text != "" {
			item, phase := "item-"+string(req.Command.MessageID), "final_answer"
			block := seam.ContentBlock{Type: seam.ContentBlockText, Text: next.text}
			if err := emit(seam.StreamEvent{EventType: seam.StreamContentDelta, ProviderItemID: &item, ProviderPhase: &phase, Delta: &seam.Content{Blocks: []seam.ContentBlock{block}}}); err != nil {
				return out, err
			}
			out.FinalAssistantReport = &seam.AssistantReportReference{Kind: seam.AssistantReportProviderItems, ProviderItemIDs: []string{item}}
		}
	} else {
		if next.text != "" {
			if err := emit(seam.StreamEvent{EventType: seam.StreamContentDelta, Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: next.text}}}}); err != nil {
				return out, err
			}
		}
		if len(next.calls) > 0 {
			out.StopReason, out.ToolCalls = seam.StopReasonToolUse, next.calls
		}
	}
	return out, emit(seam.StreamEvent{EventType: seam.StreamMessageCompleted, Terminal: true})
}

// nativeProvider is the scripted provider as a native agent route with its own home.
type nativeProvider struct{ *scriptedProvider }

func (nativeProvider) NativeHomeAffinity() seam.NativeHomeAffinity {
	home, _ := seam.NewCodexAccountHomeAffinity("account")
	return home
}

func (p *scriptedProvider) seen(key string) []turnSeen {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []turnSeen
	for _, turn := range p.turns {
		if turn.key == key {
			out = append(out, turn)
		}
	}
	return out
}

// took reports that every scripted reply is being answered with and the host
// has settled the last request's handoff.
func (p *scriptedProvider) took(key string, requests int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.script[key]) == 0 && p.handed[key] == requests
}

type rigCredential struct{}

func (rigCredential) ReferenceID() seam.CredentialReferenceID { return "credential" }
func (rigCredential) Generation() int64                       { return 7 }
func (rigCredential) AuthClass() seam.AuthClass               { return seam.AuthClassAPIKey }

// nativeRigCredential is a captured subscription sign-in as the native route needs one; nothing of it is ever applied.
type nativeRigCredential struct{ seam.CodexProtocolCredential }

func (nativeRigCredential) ReferenceID() seam.CredentialReferenceID { return "credential" }
func (nativeRigCredential) Generation() int64                       { return 7 }
func (nativeRigCredential) AuthClass() seam.AuthClass               { return seam.AuthClassSubscriptionOAuth }
func (nativeRigCredential) SourceIdentity() string                  { return "synthetic-account" }

type rigClassifier struct{}

func (rigClassifier) DecideContinuation(ctx context.Context, ev seam.ContinuationEvidence) (seam.ContinuationDecision, *seam.TypedError) {
	return continuationpolicy.Decide(ctx, ev) // the product's own policy decides whether a native thread is resumed
}

func (rigClassifier) Classify(_ context.Context, ev seam.ClassificationEvidence) seam.TypedError {
	code := seam.CodeProviderRejected
	if ev.Outcome == seam.OutcomeCancelled {
		code = seam.CodeCancelled
	}
	failure := seam.TypedError{Code: code, Phase: ev.Phase, Retryability: seam.RetryNever, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationUserAction, Message: "scripted " + string(ev.Outcome)}
	if ev.Cause != nil { // the product's classifier keeps the cause it is given
		failure.UnderlyingCause = *ev.Cause
	}
	return failure
}

type rigLog struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (l *rigLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if strings.Contains(string(p), "DAG run agent projection selected") {
		return len(p), nil // one per poll of this test
	}
	return l.buf.Write(p)
}

func (l *rigLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}
