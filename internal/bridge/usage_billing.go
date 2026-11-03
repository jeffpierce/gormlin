package bridge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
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
		phase := billingReadPhase(err)
		fields := []any{"module", "billing", "phase", phase, "error", billingErrorText(err),
			"window_start", reply.WindowStart, "window_end", reply.WindowEnd}
		if phase == seam.BillingReadPhaseShuttingDown {
			// Teardown answered a query it no longer serves: a refusal, not a fault.
			unavailable.Reason = seam.BillingReasonShuttingDown
			log.Info("billing local projection refused: shutting down", fields...)
			return unavailable
		}
		unavailable.Reason = "billing_read_unavailable"
		log.Warn("billing local projection unavailable", append(fields, "cause_type", fmt.Sprintf("%T", err))...)
		return unavailable
	}
	return &summary
}

// billingErrorText is the read error with its cause chain, bounded for the
// log. A billing ReadError's own text names only its phase, so each cause
// whose text is not already present is appended.
func billingErrorText(err error) string {
	text := err.Error()
	for cause := errors.Unwrap(err); cause != nil; cause = errors.Unwrap(cause) {
		if message := cause.Error(); !strings.Contains(text, message) {
			text += ": " + message
		}
	}
	if len(text) > 512 {
		text = text[:512]
	}
	return text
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
