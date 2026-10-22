package palace

import "time"

type embeddingPhaseTimes struct {
	configRead  time.Duration
	gateWait    time.Duration
	modelBefore time.Duration
	embedPost   time.Duration
	modelAfter  time.Duration
}

type embeddingRuntimeMetrics struct {
	total            time.Duration
	load             time.Duration
	promptEvalTokens int64
	promptEval       time.Duration
}

func embeddingMetricDuration(nanos int64) time.Duration {
	if nanos <= 0 || nanos > int64(10*time.Minute) {
		return 0
	}
	return time.Duration(nanos)
}

func embeddingMetricCount(count int64) int64 {
	if count < 0 || count > 1_000_000_000 {
		return 0
	}
	return count
}
