package ollama

import (
	"errors"
	"math"
)

const contextWindowQuantum int64 = 1024
const kvMemoryFraction = 0.40

type contextMemoryEstimate struct {
	trainedContext int64
	modelSizeBytes uint64
	physicalBytes  uint64
	kvLimitBytes   uint64
	kvAtTrained    float64
	kvBytesPerTok  float64
	capTokens      int64
	chosenTokens   int64
	known          bool
	source         string
	cause          string
}

func estimateContextMemoryWindow(trained int64, modelSize uint64, profile kvCacheProfile, physical uint64, memoryErr error) contextMemoryEstimate {
	e := contextMemoryEstimate{trainedContext: trained, modelSizeBytes: modelSize, physicalBytes: physical,
		source: "trained_context_cap_unreported"}
	switch {
	case trained <= 0:
		e.cause = "trained_context_unavailable"
	case memoryErr != nil:
		e.cause = "physical_memory_unavailable:" + safeMemoryError(memoryErr)
	case modelSize == 0:
		e.cause = "model_size_unavailable"
	case physical <= modelSize:
		e.known, e.source, e.cause = true, "memory_cap_below_minimum", "model_size_leaves_no_memory_for_kv_cache"
		if profile.known {
			e.kvAtTrained = profile.bytesForContext(trained)
			e.kvBytesPerTok = profile.bytesPerTokenAt(trained)
		}
		return e
	case !profile.known:
		e.cause = "kv_cache_facts_unavailable:" + profile.cause
	default:
		e.kvLimitBytes = uint64(float64(physical-modelSize) * kvMemoryFraction)
		e.kvAtTrained = profile.bytesForContext(trained)
		e.kvBytesPerTok = profile.bytesPerTokenAt(trained)
		low, high := int64(0), trained/contextWindowQuantum
		for low < high {
			mid := low + (high-low+1)/2
			if profile.bytesForContext(mid*contextWindowQuantum) <= float64(e.kvLimitBytes) {
				low = mid
			} else {
				high = mid - 1
			}
		}
		e.capTokens, e.known = low*contextWindowQuantum, true
		switch {
		case e.capTokens < contextWindowQuantum:
			// Zero is the largest fitting multiple. The request planner refuses
			// the turn rather than silently using Ollama's Modelfile default.
			e.chosenTokens = 0
			e.source, e.cause = "memory_cap_below_minimum", "estimated_kv_cache_exceeds_allowance_at_1024_tokens"
		case e.capTokens < trained:
			e.chosenTokens, e.source, e.cause = e.capTokens, "memory_capped_context", "trained_context_exceeds_kv_memory_allowance"
		default:
			e.chosenTokens, e.source, e.cause = trained, "trained_context", "trained_context_fits_kv_memory_allowance"
		}
		return e
	}
	e.chosenTokens = trained
	return e
}

func safeMemoryError(err error) string {
	if err == nil {
		return "not_reported"
	}
	// OS-provided diagnostics are bounded and do not contain model or user data.
	return boundedError(errors.New(err.Error()))
}

func (e contextMemoryEstimate) kvBytesPerTokenLogValue() float64 {
	if math.IsNaN(e.kvBytesPerTok) || math.IsInf(e.kvBytesPerTok, 0) {
		return 0
	}
	return math.Round(e.kvBytesPerTok*100) / 100
}
