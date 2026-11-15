package bridge

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Older readers may still supply token projections. Never pair those with a
// second read and call it the same measurement for monetary valuation.
func captureUsageSummary(ctx context.Context, reader seam.UsageReader, q seam.UsageSummaryRequest) (seam.UsageSummaryCapture, bool, error) {
	if capturer, ok := reader.(seam.UsageSummaryCapturer); ok {
		capture, err := capturer.CaptureSummary(ctx, q)
		return capture, true, err
	}
	summary, err := reader.Summary(ctx, q)
	return seam.UsageSummaryCapture{Summary: summary}, false, err
}

func valueShownUsage(ctx context.Context, valuator seam.UsageValuator, views []seam.UsageAttemptView) (*seam.UsageValuationReply, string, error) {
	if valuator == nil {
		return nil, "published_pricing_authority_unavailable", nil
	}
	capturedValuator, ok := valuator.(seam.UsageCapturedValuator)
	if !ok {
		return nil, "captured_attempt_valuation_unavailable", nil
	}
	reply, err := capturedValuator.ValueCapturedAttempts(ctx, views)
	if err != nil {
		return nil, "attempt_valuation_unavailable", err
	}
	return &reply, "", nil
}
