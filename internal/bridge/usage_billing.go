package bridge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func usageBilling(ctx context.Context, reader seam.BillingReader, reply seam.UsageSummaryReply, log *slog.Logger) *seam.BillingSummary {
	unavailable := &seam.BillingSummary{AsOf: time.Now().UTC(), State: "unavailable",
		Reason: "billing_producer_unavailable", Sources: []seam.BillingSourceView{}}
	if reader == nil {
		return unavailable
	}
	summary, err := reader.Summary(ctx, seam.BillingQuery{WindowStart: reply.WindowStart, WindowEnd: reply.WindowEnd, Filter: reply.Filter})
	if err != nil {
		unavailable.Reason = "billing_read_unavailable"
		log.Warn("billing local projection unavailable", "module", "billing", "cause_type", fmt.Sprintf("%T", err),
			"phase", billingReadPhase(err), "window_start", reply.WindowStart, "window_end", reply.WindowEnd)
		return unavailable
	}
	return &summary
}

func billingReadPhase(err error) string {
	var detail interface{ BillingReadPhase() string }
	if errors.As(err, &detail) {
		return detail.BillingReadPhase()
	}
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Source == "billing-report-reader" {
		return typed.UnderlyingCause.Type
	}
	return "unclassified"
}
