package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *Router) routeBillingReport(env Envelope, deps Deps, log *slog.Logger) {
	var request seam.BillingReportQuery
	if !decodeBillingReportQuery(env.Payload, &request) {
		r.replyError(env, seam.CodeProtocolUnqualified, "Billing report requires an exact report ID and a bounded page query.", log)
		return
	}
	reader, ok := deps.Billing.(seam.BillingReportReader)
	if !ok || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Retained billing report reading is unavailable on this host.", log)
		return
	}
	ok, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		queryCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		started := time.Now()
		reply, err := reader.ReadReport(queryCtx, request)
		if err != nil {
			log.Warn("billing report page unavailable", "module", "billing", "report_id", request.ReportID,
				"phase", billingReadPhase(err), "duration_ms", time.Since(started).Milliseconds())
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, "The retained billing report page could not be read.", log)
			return
		}
		log.Info("billing report page read", "module", "billing", "report_id", reply.Report.ID,
			"source_digest", reply.Report.SourceDigest, "rows", len(reply.Rows),
			"retained_rows", reply.Report.RowCount, "has_next_page", reply.NextCursor != "",
			"duration_ms", time.Since(started).Milliseconds())
		kind, payload := OutboundWire(KindReply, seam.SchemaBillingReport, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

func decodeBillingReportQuery(raw []byte, request *seam.BillingReportQuery) bool {
	if len(raw) > 8<<10 {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(request) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return false
	}
	return request.ReportID != "" && len(request.ReportID) <= 128 &&
		!strings.ContainsAny(string(request.ReportID), "\r\n\x00") && len(request.Cursor) <= 1024 &&
		request.Limit >= 0 && request.Limit <= 100
}
