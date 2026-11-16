package mcpclient

import (
	"context"
	"log/slog"
	"sync/atomic"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Protocol revision from which a server's requests of the client travel
// inside tool results as input requests instead of as requests of their own.
const inputRoundsProtocol = "2026-07-28"

// serverRequests answers what one server session asks of Gormlin: a question
// for the person (elicitation), the workspace folder (roots) and a model run
// on the agent's route (sampling, sampling.go).
type serverRequests struct {
	server     string
	generation uint64
	revision   uint64
	log        *slog.Logger
	observer   *rawObserver
	questions  func() Questions
	consent    func() SamplingConsent
	calls      callTracker
	roots      rootsState
	links      linkWaiters
	client     *mcp.Client
	// inputRounds is true once the negotiated protocol carries server requests
	// as input requests inside tool results.
	inputRounds atomic.Bool
}

func newServerRequests(server string, generation, revision uint64, log *slog.Logger, observer *rawObserver, deps requestDeps) *serverRequests {
	if log == nil {
		log = slog.New(slog.NewTextHandler(discardWriter{}, nil))
	}
	questions, consent := deps.questions, deps.consent
	if questions == nil {
		questions = func() Questions { return nil }
	}
	if consent == nil {
		consent = func() SamplingConsent { return nil }
	}
	r := &serverRequests{server: server, generation: generation, revision: revision, log: log, observer: observer, questions: questions, consent: consent}
	r.calls.calls = map[*trackedCall]struct{}{}
	r.roots.announced, r.roots.def = deps.defaultRoot, deps.defaultRoot
	return r
}

// capabilities is exactly what this client does: form and link questions,
// roots with change notices, and plain sampling (no tools, no included
// context: the conversation is never sent for a server).
func (r *serverRequests) capabilities() *mcp.ClientCapabilities {
	return &mcp.ClientCapabilities{
		RootsV2:     &mcp.RootCapabilities{ListChanged: true},
		Elicitation: &mcp.ElicitationCapabilities{Form: &mcp.FormElicitationCapabilities{}, URL: &mcp.URLElicitationCapabilities{}},
		Sampling:    &mcp.SamplingCapabilities{},
	}
}

// onListChanged is told "tools", "prompts" or "resources" when the server says
// that list changed.
func (r *serverRequests) clientOptions(onListChanged func(list string)) *mcp.ClientOptions {
	return &mcp.ClientOptions{
		Logger:       discardLogger(),
		Capabilities: r.capabilities(),
		// Input rounds are answered by callWithInputRounds, not the SDK's own
		// loop: that loop answers a roots input request from one client-wide
		// root set with no callback (no receipt, and no way to answer with the
		// calling conversation's folder), and never passes the server's input
		// request id to a handler.
		MultiRoundTrip:     &mcp.MultiRoundTripOptions{Disabled: true},
		ElicitationHandler: r.handleElicitation,
		// The with-tools handler takes both request shapes; the capability
		// above advertises sampling without its tools sub-capability.
		CreateMessageWithToolsHandler: r.handleSampling,
		ElicitationCompleteHandler:    r.elicitationComplete,
		ToolListChangedHandler:        func(context.Context, *mcp.ToolListChangedRequest) { onListChanged("tools") },
		PromptListChangedHandler:      func(context.Context, *mcp.PromptListChangedRequest) { onListChanged("prompts") },
		ResourceListChangedHandler:    func(context.Context, *mcp.ResourceListChangedRequest) { onListChanged("resources") },
	}
}

// attach binds the SDK client: roots/list is answered here per tool call, and
// a question the SDK refuses before reaching the handler still gets a receipt.
func (r *serverRequests) attach(client *mcp.Client) {
	r.client = client
	if roots := rootList(r.roots.announced); len(roots) > 0 {
		client.AddRoots(roots...)
	}
	client.AddReceivingMiddleware(r.receiving)
}

// connected records the negotiated protocol and logs the capability set once.
func (r *serverRequests) connected(version string) {
	r.inputRounds.Store(version >= inputRoundsProtocol)
	carried := "server_requests"
	if r.inputRounds.Load() {
		carried = "input_rounds"
	}
	r.log.Info("mcp client capabilities negotiated", "module", "mcp.client", "receipt", true, "server", r.server,
		"generation", r.generation, "config_revision", r.revision, "protocol_version", version,
		"elicitation_form", true, "elicitation_url", true, "roots", true, "roots_list_changed", true,
		"sampling", true, "sampling_tools", false, "sampling_context", false, "server_asks_carried_as", carried)
}

func (r *serverRequests) receiving(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		switch method {
		case "roots/list":
			return r.answerRootsRequest(ctx, metaOf(req))
		case "elicitation/create":
			reached := new(atomic.Bool)
			result, err := next(context.WithValue(ctx, elicitationReachedKey{}, reached), method, req)
			if err != nil && !reached.Load() {
				corr, release, _ := r.calls.correlate(ctx, metaOf(req))
				receipt := r.serverReceipt("elicitation", corr, metaOf(req))
				receipt.detail("mcp client question refused by protocol check", "error", err.Error())
				receipt.finish("refused", "protocol_check_failed")
				release()
			}
			return result, err
		}
		return next(ctx, method, req)
	}
}

type elicitationReachedKey struct{}

func metaOf(req mcp.Request) mcp.Meta {
	if req == nil || req.GetParams() == nil {
		return nil
	}
	if carrier, ok := req.GetParams().(interface{ GetMeta() map[string]any }); ok {
		return carrier.GetMeta()
	}
	return nil
}

// tieServerRequest correlates a request the server sent as its own. When it
// belongs to a call, the call is told to hand Gormlin's answer to the server
// before the call is cancelled. A refusal is the plain sentence the server is
// sent; when nothing on the wire said which of several conversations it was
// for, each of their calls fails with that sentence too.
func (r *serverRequests) tieServerRequest(ctx context.Context, meta mcp.Meta, what string) (*correlation, func(), string, string) {
	corr, release, cause := r.calls.correlate(ctx, meta)
	if corr == nil {
		if cause == "unrelated_request_during_several_conversations" {
			return nil, release, cause, r.calls.refuseUnrelated(what)
		}
		return nil, release, cause, refusalSentence(cause)
	}
	if key, _ := requestAnnotation(meta); key != "" {
		corr.call.expectAnswer(key, r.observer.expectDelivery(key))
	}
	return corr, release, "", ""
}

// handleElicitation answers a question a server sends as its own request
// (protocols before input rounds).
func (r *serverRequests) handleElicitation(ctx context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
	if reached, ok := ctx.Value(elicitationReachedKey{}).(*atomic.Bool); ok {
		reached.Store(true)
	}
	corr, release, cause, sentence := r.tieServerRequest(ctx, req.Params.Meta, "asked a question")
	defer release()
	receipt := r.serverReceipt("elicitation", corr, req.Params.Meta)
	if corr == nil {
		receipt.finish("refused", cause)
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidRequest, Message: sentence}
	}
	order := r.observer.takeElicitationOrder(req.Params)
	result, err := r.elicit(corr, receipt, req.Params, order)
	if err != nil {
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidRequest, Message: err.Error()}
	}
	return result, nil
}

// handleSampling answers a server's own sampling/createMessage request
// (protocols before input rounds); a refusal is a JSON-RPC error with the
// plain cause, and the server decides what its call does next.
func (r *serverRequests) handleSampling(ctx context.Context, req *mcp.CreateMessageWithToolsRequest) (*mcp.CreateMessageWithToolsResult, error) {
	corr, release, cause, sentence := r.tieServerRequest(ctx, req.Params.Meta, "asked to run a model")
	defer release()
	receipt := r.serverReceipt("sampling", corr, req.Params.Meta)
	if corr == nil {
		receipt.finish("refused", cause)
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidRequest, Message: sentence}
	}
	result, err := r.sample(corr, receipt, req.Params)
	if err != nil {
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidRequest, Message: err.Error()}
	}
	return result, nil
}

// elicitationComplete records a server's notice that a link it asked the
// person to open has been finished.
func (r *serverRequests) elicitationComplete(_ context.Context, req *mcp.ElicitationCompleteNotificationRequest) {
	id := ""
	if req != nil && req.Params != nil {
		id = req.Params.ElicitationID
	}
	r.log.Info("mcp client link question completed by server", "module", "mcp.client", "receipt", true, "server", r.server,
		"generation", r.generation, "elicitation_id", id, "waiting_call_told", r.links.complete(id))
}
