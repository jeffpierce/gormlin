package pricing

import (
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func ollamaRatePeriod(request seam.PricingEstimateRequest, snapshot *seam.PricingSnapshot) (string, string) {
	if snapshot == nil {
		return "peak", ""
	}
	var window *seam.PricingOffPeakWindow
	for i := range snapshot.Rates {
		rate := &snapshot.Rates[i]
		if rate.RatePeriod != "off_peak" || !rateMatchesRequest(rate, request) {
			continue
		}
		if rate.OffPeakWindow == nil {
			return "", "off_peak_window_unavailable"
		}
		if window != nil && *window != *rate.OffPeakWindow {
			return "", "off_peak_window_ambiguous"
		}
		window = rate.OffPeakWindow
	}
	if window == nil {
		return "peak", ""
	}
	if request.AttemptedAt == nil {
		return "", "attempt_time_unobserved_for_rate_period"
	}
	if ollamaIsOffPeak(window, *request.AttemptedAt) {
		return "off_peak", ""
	}
	return "peak", ""
}

func ollamaIsOffPeak(w *seam.PricingOffPeakWindow, at time.Time) bool {
	at = at.UTC()
	if (at.Weekday() == time.Saturday || at.Weekday() == time.Sunday) && w.WeekendOffPeakAllDay {
		return true
	}
	minute := at.Hour()*60 + at.Minute()
	return minute < w.WeekdayPeakStartMinuteUTC || minute >= w.WeekdayPeakEndMinuteUTC
}

func ollamaCategoryBasis(category string) string {
	switch strings.TrimSpace(category) {
	case "input":
		return "uncached_input_tokens"
	case "cache_read":
		return "cached_input_tokens"
	case "output":
		return "output_tokens"
	default:
		return "published_token_rate"
	}
}
