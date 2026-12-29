package pricing

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// hostUsage reads a request's counts and time the way its host's own documents
// define them, and names what they leave open.
func hostUsage(request seam.PricingEstimateRequest, snapshot *seam.PricingSnapshot) (seam.PricingEstimateRequest, []string) {
	switch request.VendorID {
	case seam.PricingSourceXAI:
		// xAI bills reasoning as output but does not count it in
		// completion_tokens: its example has 32 in, 9 out, 94 reasoning and 135
		// in all (docs.grok.com, developers/rest-api-reference/inference/chat-completions).
		output, reasoning := request.Counters.OutputTokens, request.Counters.ReasoningTokens
		if output == nil {
			break
		}
		if reasoning == nil {
			return request, []string{"reasoning_tokens_unobserved"}
		}
		sum, ok := checkedTokenSum(*output, *reasoning)
		if !ok {
			return request, []string{"negative_usage_count"}
		}
		request.Counters.OutputTokens = &sum
	case seam.PricingSourceMistral:
		for _, rule := range snapshot.Rules {
			if rule.Name == seam.PricingRuleNoCacheCount && request.Counters.CacheReadTokens == nil {
				request.Counters.CacheReadTokens = intPtr(0)
			}
		}
	case seam.PricingSourceDeepSeek:
		if reason := peakReason(request, snapshot); reason != "" {
			return request, []string{reason}
		}
	}
	return request, nil
}

// peakReason says what a DeepSeek request's cost leaves out for the hour it
// ran in. Requests are counted at the off-peak price (selectRate): in peak
// hours the price is double unless the day is a Chinese public holiday, and a
// request that touches both has no stated price, so both are "at least".
func peakReason(request seam.PricingEstimateRequest, snapshot *seam.PricingSnapshot) string {
	var hours []seam.PricingPeakHours
	for i := range snapshot.Rates {
		if rateMatchesRequest(&snapshot.Rates[i], request) {
			hours = snapshot.Rates[i].WeekdayPeakHours
			break
		}
	}
	if len(hours) == 0 {
		return ""
	}
	if request.AttemptedAt == nil {
		return "attempt_time_unobserved_for_rate_period"
	}
	from := request.AttemptedAt.UTC()
	to := from
	if request.EndedAt != nil && request.EndedAt.After(from) {
		to = request.EndedAt.UTC()
	}
	// Ends at the first weekday the request touches peak hours on.
	for day := from.Truncate(24 * time.Hour); !day.After(to); day = day.Add(24 * time.Hour) {
		if day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
			continue
		}
		for _, peak := range hours {
			start, end := day.Add(time.Duration(peak.StartMinuteUTC)*time.Minute), day.Add(time.Duration(peak.EndMinuteUTC)*time.Minute)
			if !from.Before(end) || to.Before(start) {
				continue
			}
			if from.Before(start) || !to.Before(end) {
				return seam.PricePeakChange
			}
			return seam.PricePeakHour
		}
	}
	return ""
}
