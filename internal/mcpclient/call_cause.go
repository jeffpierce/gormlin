package mcpclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// jsonrpcRejectedCode is the SDK's ErrRejected ("rejected by transport"):
// the request did not get a JSON-RPC answer. It is not the server's answer.
const jsonrpcRejectedCode = -32005

// classifyCallFailure types why a call failed from what was seen where it
// failed: the call's own context, the HTTP round (callWire), then the SDK's
// typed errors. It never matches error text. sessionID, and every session id
// the round's HTTP exchange carried, is scrubbed from every text it keeps.
func classifyCallFailure(ctx context.Context, w wireSnapshot, err error, sessionID string) callEnd {
	end := classifyWire(ctx, w, err)
	if end.cause.Detail == "" && err != nil {
		end.cause.Detail = err.Error()
	}
	if len(end.cause.Chain) == 0 {
		end.cause.Chain = unwrapChain(err)
	}
	end.cause.Chain = append([]string(nil), end.cause.Chain...)
	ids := w.scrubIDs(sessionID)
	end.cause.Detail = scrubSessionIDs(end.cause.Detail, ids)
	for i, link := range end.cause.Chain {
		end.cause.Chain[i] = scrubSessionIDs(link, ids)
	}
	return end
}

// scrubIDs is sessionID and the session ids the round carried.
func (w wireSnapshot) scrubIDs(sessionID string) []string {
	return append([]string{sessionID}, w.sessionIDs...)
}

// errSessionEnded is the cause of a call stopped because its session ended.
var errSessionEnded = errors.New("MCP session ended")

func classifyWire(ctx context.Context, w wireSnapshot, err error) callEnd {
	if ctx != nil && ctx.Err() != nil && !(errors.Is(context.Cause(ctx), errSessionEnded) && w.failed()) {
		if errors.Is(context.Cause(ctx), context.DeadlineExceeded) {
			return callEnd{outcome: seam.UnitOutcomeTimeout, effect: seam.EffectUnknown, actionable: true,
				cause: seam.Cause{Source: "context", Type: "timed_out", Phase: seam.PhaseTransport, Retryability: seam.RetryCauseDependent}}
		}
		return callEnd{outcome: seam.UnitOutcomeCancelled, effect: seam.EffectUnknown,
			cause: seam.Cause{Code: seam.CodeCancelled, Source: "context", Type: "cancelled", Phase: seam.PhaseCancellation, Retryability: seam.RetryAfterUserAction}}
	}
	if m := w.mismatch; m != nil {
		return callEnd{outcome: seam.UnitOutcomeFailed, effect: seam.EffectUnknown, actionable: true, httpStatus: m.status, rpcCode: m.rpcCode,
			cause: seam.Cause{Code: seam.CodeProtocolUnqualified, Source: "mcp_server", Type: "jsonrpc_id_mismatch", Phase: seam.PhaseProvider,
				Retryability: seam.RetryNever, Detail: m.Error() + ": " + m.rpcMessage}}
	}
	if authenticationRejected(w.status) {
		return callEnd{outcome: seam.UnitOutcomeRefused, effect: seam.EffectNone, actionable: true, httpStatus: w.status,
			cause: seam.Cause{Code: seam.CodeAuthRejected, Source: "mcp_server", Type: "auth_required", Phase: seam.PhaseCredential,
				Retryability: seam.RetryAfterUserAction, Detail: fmt.Sprintf("HTTP %d", w.status)}}
	}
	if w.transportErr != nil {
		end := classifyTransport(w.transportErr)
		end.cause.Detail, end.cause.Chain = w.transportErr.Error(), unwrapChain(w.transportErr)
		if w.accepted || w.status != 0 {
			// The round also had an HTTP answer: the request reached the server
			// before a resumed or retried exchange failed.
			end = end.afterDelivery()
			end.httpStatus = w.status
		}
		return end
	}
	if a := w.answer; a != nil {
		// The server's own answer, whatever its code: a server may send a code
		// the SDK also uses, and it is still the server's.
		return serverAnswered(*a, w.status)
	}
	if w.accepted && w.resumeStatus != 0 && (w.resumeStatus < 200 || w.resumeStatus >= 300) {
		return resumeRejected(w.resumeStatus)
	}
	if w.status != 0 && (w.status < 200 || w.status >= 300) {
		return httpStatusEnd(w.status)
	}
	var rpc *jsonrpc.Error
	if errors.As(err, &rpc) && rpc.Code != jsonrpcRejectedCode {
		// A JSON-RPC error with no answer from the server on the wire: the SDK
		// made it, or the answer was too large to observe. Who spoke is not
		// known, so the cause says so and the effect stays unknown.
		return callEnd{outcome: seam.UnitOutcomeFailed, effect: seam.EffectUnknown, actionable: true, httpStatus: w.status, rpcCode: rpc.Code,
			cause: seam.Cause{Source: "unattributed", Type: "jsonrpc_error_unattributed", Phase: seam.PhaseProvider,
				Retryability: seam.RetryCauseDependent, Detail: fmt.Sprintf("JSON-RPC error %d: %s", rpc.Code, rpc.Message)}}
	}
	if w.bodyErr != nil && !errors.Is(w.bodyErr, io.EOF) {
		end := classifyTransport(w.bodyErr)
		end.effect, end.httpStatus = seam.EffectUnknown, w.status
		end.cause.Phase, end.cause.Detail, end.cause.Chain = seam.PhaseStream, w.bodyErr.Error(), unwrapChain(w.bodyErr)
		return end
	}
	return classifyTransport(err)
}

// serverAnswered is a JSON-RPC error the server sent for this call. Only the
// codes JSON-RPC defines for a request the server did not run (parse error,
// invalid request, unknown method, invalid params) are a refusal with no
// effect. Any other code, an internal error, a server-range code or one the
// application chose, may come after the tool began: the effect is unknown
// and a retry may repeat it.
func serverAnswered(a rpcAnswer, status int) callEnd {
	if a.malformed {
		return callEnd{outcome: seam.UnitOutcomeFailed, effect: seam.EffectUnknown, actionable: true, httpStatus: status, rpcCode: a.Code,
			cause: seam.Cause{Code: seam.CodeProtocolUnqualified, Source: "mcp_server", Type: "malformed_response", Phase: seam.PhaseProvider,
				Retryability: seam.RetryNever, Detail: fmt.Sprintf("reply carried a result and JSON-RPC error %d: %s", a.Code, a.Message)}}
	}
	end := callEnd{outcome: seam.UnitOutcomeFailed, effect: seam.EffectUnknown, actionable: true, httpStatus: status, rpcCode: a.Code,
		cause: seam.Cause{Code: seam.CodeProviderRejected, Source: "mcp_server", Type: "jsonrpc_error", Phase: seam.PhaseProvider,
			Retryability: seam.RetryCauseDependent, Detail: fmt.Sprintf("JSON-RPC error %d: %s", a.Code, a.Message)}}
	switch a.Code {
	case jsonrpc.CodeParseError, jsonrpc.CodeInvalidRequest, jsonrpc.CodeMethodNotFound, jsonrpc.CodeInvalidParams:
		end.outcome, end.effect, end.actionable, end.cause.Retryability = seam.UnitOutcomeRefused, seam.EffectNone, false, seam.RetryNever
	}
	return end
}

// resumeRejected is a call whose POST the server accepted, whose event
// stream broke, and whose resume the server then refused. The request was
// delivered, so whatever the resume's status says, the effect is unknown.
func resumeRejected(status int) callEnd {
	end := callEnd{outcome: seam.UnitOutcomeFailed, effect: seam.EffectUnknown, actionable: true, httpStatus: status,
		cause: seam.Cause{Source: "mcp_server", Type: "resume_rejected", Phase: seam.PhaseStream, Retryability: seam.RetryCauseDependent,
			Detail: fmt.Sprintf("HTTP %d to the stream resume", status)}}
	if authenticationRejected(status) {
		end.cause.Code, end.cause.Type, end.cause.Phase, end.cause.Retryability = seam.CodeAuthRejected, "auth_required", seam.PhaseCredential, seam.RetryAfterUserAction
	}
	return end
}

// httpStatusEnd is a non-2xx answer other than 401 or 403. A 4xx says the
// request was not accepted, so nothing ran (the server's claim, by HTTP's
// meaning of the class). A 5xx or 429 may come after the tool began (a proxy
// timing out, a server failing mid-call), so its effect is unknown and a
// retry is not claimed safe.
func httpStatusEnd(status int) callEnd {
	end := callEnd{outcome: seam.UnitOutcomeFailed, effect: seam.EffectNone, actionable: true, httpStatus: status,
		cause: seam.Cause{Source: "mcp_server", Type: "http_status", Phase: seam.PhaseProvider, Retryability: seam.RetryNever,
			Detail: fmt.Sprintf("HTTP %d", status)}}
	if status >= 500 || status == 429 {
		end.effect, end.cause.Retryability = seam.EffectUnknown, seam.RetryCauseDependent
	}
	return end
}

// classifyTransport types a transport error by its Go types: refused dial,
// unresolved name, timeout, a connection that closed or reset, Gormlin's own
// endpoint boundary, and the SDK's closed connection.
func classifyTransport(err error) callEnd {
	end := callEnd{outcome: seam.UnitOutcomeFailed, effect: seam.EffectUnknown, actionable: true,
		cause: seam.Cause{Source: "transport", Type: "transport_error", Phase: seam.PhaseTransport, Retryability: seam.RetryCauseDependent}}
	var dns *net.DNSError
	var netErr net.Error
	var op *net.OpError
	switch {
	case err == nil:
		end.cause.Source, end.cause.Type = "mcp_client", "no_error_recorded"
	case errors.Is(err, errStreamEventRejected):
		end.cause.Source, end.cause.Type, end.cause.Phase = "mcp_server", "stream_event_rejected", seam.PhaseStream
	case errors.Is(err, errEndpointOrigin):
		end.outcome, end.effect, end.actionable = seam.UnitOutcomeRefused, seam.EffectNone, true
		end.cause.Source, end.cause.Type, end.cause.Phase, end.cause.Retryability = "gormlin", originRefusedCause, seam.PhaseRouting, seam.RetryNever
	case dialRefusedErrno(err):
		end.effect, end.cause.Type, end.cause.Retryability = seam.EffectNone, "dial_refused", seam.RetrySafeAfterBackoff
	case errors.As(err, &dns):
		end.effect, end.cause.Type, end.cause.Retryability = seam.EffectNone, "dns_unresolved", seam.RetrySafeAfterBackoff
	case errors.As(err, &netErr) && netErr.Timeout():
		end.outcome, end.cause.Type = seam.UnitOutcomeTimeout, "transport_timeout"
		if errors.As(err, &op) && op.Op == "dial" {
			end.effect = seam.EffectNone
		}
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		end.cause.Type = "transport_eof"
	case connectionClosedErrno(err), errors.Is(err, net.ErrClosed), errors.Is(err, mcp.ErrConnectionClosed):
		end.cause.Type = "transport_closed"
	case errors.As(err, &op) && op.Op == "dial":
		end.effect, end.cause.Type = seam.EffectNone, "dial_failed"
	default:
		// Not a transport error Gormlin can name: keep its Go type so nothing
		// is lost, and say plainly that it was not classified.
		end.cause.Source, end.cause.Type = "mcp_sdk", "unclassified"
		end.cause.Chain = append([]string{fmt.Sprintf("go_type=%T", err)}, unwrapChain(err)...)
	}
	return end
}

// unwrapChain is each wrapped error's text, outermost first, following
// joined errors too, bounded.
func unwrapChain(err error) []string {
	const maxLinks = 8
	var chain []string
	queue := []error{err}
	for len(queue) > 0 && len(chain) < maxLinks {
		next := queue[0]
		queue = queue[1:]
		if next == nil {
			continue
		}
		if next != err {
			chain = append(chain, next.Error())
		}
		switch u := next.(type) {
		case interface{ Unwrap() []error }:
			queue = append(queue, u.Unwrap()...)
		case interface{ Unwrap() error }:
			queue = append(queue, u.Unwrap())
		}
	}
	return chain
}
