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
// for the person (elicitation) and the workspace folder (roots). Gormlin does
// not run a model for a server: sampling is neither advertised nor answered.
// A sampling handler attaches in two places beside elicitation:
// ClientOptions.CreateMessageHandler in clientOptions (server requests) and
// the CreateMessage case of fulfillOne in input_rounds.go (input rounds).
type serverRequests struct {
	server     string
	generation uint64
	revision   uint64
	log        *slog.Logger
	observer   *rawObserver
	questions  func() Questions
	calls      callTracker
	roots      rootsState
	client     *mcp.Client
	// inputRounds is true once the negotiated protocol carries server requests
	// as input requests inside tool results.
	inputRounds atomic.Bool
}

func newServerRequests(server string, generation, revision uint64, log *slog.Logger, observer *rawObserver, deps requestDeps) *serverRequests {
	if log == nil {
		log = slog.New(slog.NewTextHandler(discardWriter{}, nil))
	}
	questions := deps.questions
	if questions == nil {
		questions = func() Questions { return nil }
	}
	r := &serverRequests{server: server, generation: generation, revision: revision, log: log, observer: observer, questions: questions}
	r.calls.calls = map[*trackedCall]struct{}{}
	r.roots.announced, r.roots.def = deps.defaultRoot, deps.defaultRoot
	return r
}

// capabilities is exactly what this client does: form and link questions,
// and roots with change notices. No sampling.
func (r *serverRequests) capabilities() *mcp.ClientCapabilities {
	return &mcp.ClientCapabilities{
		RootsV2:     &mcp.RootCapabilities{ListChanged: true},
		Elicitation: &mcp.ElicitationCapabilities{Form: &mcp.FormElicitationCapabilities{}, URL: &mcp.URLElicitationCapabilities{}},
	}
}

func (r *serverRequests) clientOptions(onToolsChanged func()) *mcp.ClientOptions {
	return &mcp.ClientOptions{
		Logger:       discardLogger(),
		Capabilities: r.capabilities(),
		// Input rounds are answered by callWithInputRounds, not the SDK's own
		// loop: that loop answers a roots input request from one client-wide
		// root set with no callback (no receipt, and no way to answer with the
		// calling conversation's folder), and never passes the server's input
		// request id to a handler.
		MultiRoundTrip:             &mcp.MultiRoundTripOptions{Disabled: true},
		ElicitationHandler:         r.handleElicitation,
		ElicitationCompleteHandler: r.elicitationComplete,
		ToolListChangedHandler:     func(context.Context, *mcp.ToolListChangedRequest) { onToolsChanged() },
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
		"sampling", false, "server_asks_carried_as", carried)
}

func (r *serverRequests) receiving(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		switch method {
		case "roots/list":
			return r.answerRootsRequest(ctx)
		case "elicitation/create":
			reached := new(atomic.Bool)
			result, err := next(context.WithValue(ctx, elicitationReachedKey{}, reached), method, req)
			if err != nil && !reached.Load() {
				corr, release, _ := r.calls.correlate(ctx)
				receipt := r.receipt("elicitation", "", corr, "server_request")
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

// handleElicitation answers a question a server sends as its own request
// (protocols before input rounds). It belongs to the tool call in flight.
func (r *serverRequests) handleElicitation(ctx context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
	if reached, ok := ctx.Value(elicitationReachedKey{}).(*atomic.Bool); ok {
		reached.Store(true)
	}
	corr, release, cause := r.calls.correlate(ctx)
	defer release()
	receipt := r.receipt("elicitation", "", corr, "server_request")
	if corr == nil {
		receipt.finish("refused", cause)
		return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidRequest, Message: refusalSentence(cause)}
	}
	order := r.observer.takeElicitationOrder(req.Params)
	result, err := r.elicit(corr, receipt, req.Params, order)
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
		"generation", r.generation, "elicitation_id", id)
}
