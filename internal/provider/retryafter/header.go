package retryafter

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Milliseconds retains a bounded Retry-After header as evidence, not as
// authority to resend a provider request. Invalid or excessive delays stay
// unknown; they must not turn into an immediate retry.
func Milliseconds(value string, now time.Time) *int64 {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 64 {
		return nil
	}
	const maxDelay = 24 * time.Hour
	var delay time.Duration
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil {
		if seconds < 0 || seconds > int64(maxDelay/time.Second) {
			return nil
		}
		delay = time.Duration(seconds) * time.Second
	} else if at, err := http.ParseTime(value); err == nil {
		delay = at.Sub(now)
		if delay < 0 || delay > maxDelay {
			return nil
		}
	} else {
		return nil
	}
	ms := delay.Milliseconds()
	return &ms
}

// FromHeaders extracts the longest bounded provider wait hint used by the
// shared inference retry policy. It supports standard Retry-After, the
// millisecond variant used by some gateways, OpenAI reset durations, and
// Anthropic RFC3339 reset timestamps. Bounded long delays stay visible to the
// caller, which can decline a retry that exceeds its turn budget instead of
// retrying earlier than requested.
func FromHeaders(headers http.Header, now time.Time) *int64 {
	if headers == nil {
		return nil
	}
	var longest int64
	for _, candidate := range []int64{
		parseDelay(headers.Get("Retry-After"), now),
		parseMilliseconds(headers.Get("Retry-After-Ms")),
		parseReset(headers.Get("x-ratelimit-reset-requests"), now, false),
		parseReset(headers.Get("x-ratelimit-reset-tokens"), now, false),
		parseReset(headers.Get("x-ratelimit-reset-project-tokens"), now, false),
		parseReset(headers.Get("anthropic-ratelimit-requests-reset"), now, true),
		parseReset(headers.Get("anthropic-ratelimit-tokens-reset"), now, true),
		parseReset(headers.Get("ratelimit-reset"), now, true),
		parseReset(headers.Get("x-ratelimit-reset"), now, true),
	} {
		if candidate > longest {
			longest = candidate
		}
	}
	if longest <= 0 {
		if hint := Milliseconds(headers.Get("Retry-After"), now); hint != nil && *hint == 0 {
			return hint
		}
		if immediateHint(headers, now) {
			zero := int64(0)
			return &zero
		}
		return nil
	}
	return &longest
}

func immediateHint(headers http.Header, now time.Time) bool {
	if value, err := strconv.ParseInt(strings.TrimSpace(headers.Get("Retry-After-Ms")), 10, 64); err == nil && value == 0 {
		return true
	}
	for _, header := range []struct {
		name           string
		allowTimestamp bool
	}{
		{"x-ratelimit-reset-requests", false},
		{"x-ratelimit-reset-tokens", false},
		{"x-ratelimit-reset-project-tokens", false},
		{"anthropic-ratelimit-requests-reset", true},
		{"anthropic-ratelimit-tokens-reset", true},
		{"ratelimit-reset", true},
		{"x-ratelimit-reset", true},
	} {
		if resetIsImmediate(headers.Get(header.name), now, header.allowTimestamp) {
			return true
		}
	}
	return false
}

func resetIsImmediate(value string, now time.Time, allowTimestamp bool) bool {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 64 {
		return false
	}
	if delay, err := time.ParseDuration(value); err == nil {
		return delay <= 0
	}
	if at, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return !at.After(now)
	}
	if allowTimestamp {
		if seconds, err := strconv.ParseFloat(value, 64); err == nil && !math.IsNaN(seconds) && !math.IsInf(seconds, 0) {
			if seconds > 1_000_000_000 {
				return !time.Unix(int64(seconds), 0).After(now)
			}
			return seconds <= 0
		}
	}
	return false
}

func parseDelay(value string, now time.Time) int64 {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 64 {
		return 0
	}
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil {
		if seconds < 0 {
			return 0
		}
		if seconds > int64((24*time.Hour)/time.Second) {
			return int64((24*time.Hour)/time.Millisecond) + 1
		}
		return (time.Duration(seconds) * time.Second).Milliseconds()
	}
	if at, err := http.ParseTime(value); err == nil {
		delay := at.Sub(now)
		if delay < 0 {
			return 0
		}
		if delay > 24*time.Hour {
			return int64((24*time.Hour)/time.Millisecond) + 1
		}
		return delay.Milliseconds()
	}
	return 0
}

func parseMilliseconds(value string) int64 {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 16 {
		return 0
	}
	ms, err := strconv.ParseInt(value, 10, 64)
	if err != nil || ms <= 0 {
		return 0
	}
	if ms > int64((7*24*time.Hour)/time.Millisecond) {
		return int64((7*24*time.Hour)/time.Millisecond) + 1
	}
	return ms
}

func parseReset(value string, now time.Time, allowTimestamp bool) int64 {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 64 {
		return 0
	}
	if delay, err := time.ParseDuration(value); err == nil {
		return boundedMS(delay)
	}
	if at, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return boundedMS(at.Sub(now))
	}
	if allowTimestamp {
		if seconds, err := strconv.ParseFloat(value, 64); err == nil && !math.IsNaN(seconds) && !math.IsInf(seconds, 0) {
			if seconds > 1_000_000_000 {
				delay := seconds - float64(now.Unix())
				return boundedSecondsMS(delay)
			}
			return boundedSecondsMS(seconds)
		}
	}
	return 0
}

func boundedMS(delay time.Duration) int64 {
	if delay <= 0 {
		return 0
	}
	if delay > 7*24*time.Hour {
		return int64((7*24*time.Hour)/time.Millisecond) + 1
	}
	return delay.Milliseconds()
}

func boundedSecondsMS(seconds float64) int64 {
	if seconds <= 0 {
		return 0
	}
	if seconds > (7 * 24 * 60 * 60) {
		return int64((7*24*time.Hour)/time.Millisecond) + 1
	}
	return time.Duration(seconds * float64(time.Second)).Milliseconds()
}
