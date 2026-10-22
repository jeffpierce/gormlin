package bridge

import "sort"

func recordUsageValuationReason(group *usageModelSum, reason string) {
	if reason == "" {
		return
	}
	if len(reason) > 96 {
		reason = "unpriced_reason_unavailable"
	}
	group.reasons[reason] = struct{}{}
}

func sortedUsageValuationReasons(values map[string]struct{}) []string {
	out := make([]string, 0, len(values))
	for reason := range values {
		out = append(out, reason)
	}
	sort.Strings(out)
	return out
}
