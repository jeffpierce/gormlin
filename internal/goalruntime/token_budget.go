package goalruntime

import (
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// tokenBudgetObservation measures a token budget from what the goal's linked
// requests have counted so far. A request that is still running has no
// counters yet: it is counted at a later boundary, so the count is partial and
// says so, and the goal is judged on the total measured. Only a failed read of
// the usage records leaves the budget unmeasured.
func tokenBudgetObservation(budget seam.GoalBudget, ids, unallocated []seam.OpaqueID, views []seam.UsageAttemptView, readErr error, at time.Time,
	fault func(seam.UsageAttemptView, requestTokens)) seam.GoalBudgetObservation {
	o := seam.GoalBudgetObservation{BudgetID: budget.BudgetID, Unit: budget.Unit, ObservedAt: at, Counts: seam.GoalTokenBudgetCounts, LinkedRequests: len(ids)}
	if readErr != nil {
		o.State, o.Coverage, o.Unmeasured = "unavailable", "unavailable", seam.GoalBudgetUsageUnreadable
		o.Reason = "the usage records could not be read: " + readErr.Error()
		return o
	}
	byID := make(map[seam.OpaqueID]seam.UsageAttemptView, len(views))
	for _, view := range views {
		byID[view.Attribution.AttemptID] = view
	}
	var counted, cacheRead int64
	estimated, incomplete := 0, 0
	for _, id := range ids {
		view, ok := byID[id]
		if !ok {
			o.RequestsWithoutCounters++
			continue
		}
		share := attemptTokens(view)
		if !share.known {
			o.RequestsWithoutCounters++
			continue
		}
		if share.fault && fault != nil {
			fault(view, share)
		}
		counted, cacheRead = addTokens(counted, share.counted), addTokens(cacheRead, share.cacheRead)
		switch {
		case share.full:
		case view.HostEstimate != nil:
			estimated++
		default:
			incomplete++
		}
	}
	value, left := strconv.FormatInt(counted, 10), strconv.FormatInt(cacheRead, 10)
	o.State, o.ObservedValue, o.CacheReadExcluded, o.Coverage = "within_limit", &value, &left, "complete"
	switch {
	case o.RequestsWithoutCounters > 0:
		o.Coverage = "partial"
		o.Reason = fmt.Sprintf("%d of %d linked requests have no usage counters yet; they are counted at a later turn boundary", o.RequestsWithoutCounters, len(ids))
	case estimated > 0:
		// The provider reported no usage for these (a rejected or cut-off
		// request), so they count at the host's estimate of what was sent.
		o.Coverage, o.Reason = "partial", fmt.Sprintf("%s counted from an estimate, because the provider reported no usage", requestCount(estimated))
	case incomplete > 0:
		o.Coverage, o.Reason = "partial", requestCount(incomplete)+" with only part of the usage reported"
	case len(unallocated) > 0:
		o.Coverage, o.Reason = "partial", fmt.Sprintf("%d requests of this conversation are not attributed to the goal", len(unallocated))
	}
	return o
}

func requestCount(n int) string {
	if n == 1 {
		return "1 request"
	}
	return strconv.Itoa(n) + " requests"
}

// requestTokens is one linked request's share of a token budget.
type requestTokens struct {
	counted   int64 // tokens not read from cache
	cacheRead int64 // tokens left out of the count as read from cache
	known     bool  // the request has usage counters
	full      bool  // the counters are the provider's complete count
	fault     bool  // the cache-read count is larger than the input it is part of
}

// attemptTokens is the one rule for what a token budget counts of a request:
// its tokens that were not read from cache, which are new input, cache writes
// and output. Every provider's usage is stored with input that already holds
// its cache reads and cache writes (Anthropic's input is derived as new input +
// cache read + cache write; OpenAI, Codex and Gemini report cached tokens as
// part of their input; Ollama reports no cache figure), which is also how
// pricing reads it, so the cache-read count is taken out of the request's
// total once. With no cache-read figure nothing is taken out and the request is
// still fully counted. A cache-read count larger than the input that holds it
// is a counter fault: the request counts its output and cache writes.
func attemptTokens(view seam.UsageAttemptView) requestTokens {
	if view.NoEffectQualified {
		return requestTokens{known: true, full: true}
	}
	c := view.Counters
	input, output := nonNegative(c.InputTokens), nonNegative(c.OutputTokens)
	var out requestTokens
	var total int64
	switch {
	case nonNegative(c.TotalTokens) != nil:
		total, out.known, out.full = *c.TotalTokens, true, view.Coverage == "complete"
	case input != nil || output != nil:
		total, out.known = addTokens(valueOf(input), valueOf(output)), true
	default:
		return out
	}
	read := valueOf(nonNegative(c.CacheReadTokens))
	if read == 0 || input == nil && nonNegative(c.TotalTokens) == nil {
		// Without input in the count there is no cache read in it either.
		out.counted = total
		return out
	}
	holds := total
	if input != nil {
		holds = *input
	}
	if read > holds || read > total {
		justified := valueOf(output)
		if write := valueOf(nonNegative(c.CacheWriteTokens)); write <= holds {
			justified = addTokens(justified, write)
		}
		justified = min(justified, total)
		out.counted, out.cacheRead, out.fault = justified, total-justified, true
		return out
	}
	out.counted, out.cacheRead = total-read, read
	return out
}

func nonNegative(value *int64) *int64 {
	if value == nil || *value < 0 {
		return nil
	}
	return value
}

func valueOf(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

// addTokens sums two counts, holding at the largest count instead of wrapping.
func addTokens(a, b int64) int64 {
	if b > math.MaxInt64-a {
		return math.MaxInt64
	}
	return a + b
}
