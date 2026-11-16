package mcpclient

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// requestReceipt is the one INFO line every request a server makes of Gormlin
// ends with. It names who asked and what the request belonged to, how long it
// waited and how it ended; never the question, the answer or a path.
type requestReceipt struct {
	r              *serverRequests
	kind           string
	requestID      seam.OpaqueID
	inputRequestID string
	// serverRequestID is the JSON-RPC id of a request the server sent as its own.
	serverRequestID string
	path            string
	corr            *correlation
	started         time.Time
}

// receipt starts one. path is input_round when the request came inside a tool
// result, server_request when the server sent it as its own request.
func (r *serverRequests) receipt(kind, inputRequestID string, corr *correlation, path string) *requestReceipt {
	return &requestReceipt{r: r, kind: kind, requestID: seam.NewOpaqueID(), inputRequestID: inputRequestID,
		path: path, corr: corr, started: time.Now()}
}

// serverReceipt starts the receipt of a request the server sent as its own.
func (r *serverRequests) serverReceipt(kind string, corr *correlation, meta mcp.Meta) *requestReceipt {
	receipt := r.receipt(kind, "", corr, "server_request")
	receipt.serverRequestID, _ = requestAnnotation(meta)
	return receipt
}

// finish logs the outcome: answered, declined, cancelled or refused (with the
// cause). extra carries counts or decisions, never values.
func (rc *requestReceipt) finish(outcome, cause string, extra ...any) {
	args := []any{"module", "mcp.client", "receipt", true, "server", rc.r.server, "generation", rc.r.generation,
		"config_revision", rc.r.revision, "kind", rc.kind, "request_id", rc.requestID, "path", rc.path}
	if rc.inputRequestID != "" {
		args = append(args, "input_request_id", rc.inputRequestID)
	}
	if rc.serverRequestID != "" {
		args = append(args, "server_request_id", rc.serverRequestID)
	}
	if rc.corr != nil {
		args = append(args, "conversation_id", rc.corr.conversation, "operation_id", rc.corr.operation, "tool_call_id", rc.corr.toolCall)
	}
	args = append(args, "wait_ms", time.Since(rc.started).Milliseconds(), "outcome", outcome)
	if cause != "" {
		args = append(args, "cause", cause)
	}
	args = append(args, extra...)
	rc.r.log.Info("mcp client server request settled", args...)
}

// detail logs at DEBUG what the request asks for in shape only: field names,
// kinds and counts.
func (rc *requestReceipt) detail(message string, args ...any) {
	base := []any{"module", "mcp.client", "server", rc.r.server, "generation", rc.r.generation, "kind", rc.kind, "request_id", rc.requestID}
	rc.r.log.Debug(message, append(base, args...)...)
}
