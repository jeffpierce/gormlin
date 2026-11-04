package managedbroker

import "github.com/jeffpierce/gormlin/internal/provider/codex/appserver"

func (p *Participant) logRequestShapeFailure(method, cause string, size int) {
	if p == nil || p.broker == nil || p.broker.owner == nil || p.broker.owner.log == nil {
		return
	}
	attrs := []any{"module", "provider.codex.broker", "method", method, "cause_type", cause,
		"request_bytes", size, "max_request_bytes", appserver.MaxRequestParamsBytes}
	attrs = append(attrs, "operation_id", p.spec.OperationID, "trace_id", p.spec.TraceID)
	p.broker.owner.log.Info("managed Codex request rejected before dispatch", append(attrs, "receipt", true)...)
}
