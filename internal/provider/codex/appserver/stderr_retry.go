package appserver

import (
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// RetryObservation describes a sampling retry reported by Codex for one turn.
type RetryObservation struct {
	TurnID     string
	Attempt    int
	MaxRetries int
	Delay      time.Duration
	HTTPStatus int // Zero when Codex did not report an HTTP status.
	ObservedAt time.Time
}

const (
	retryTarget     = "codex_core::responses_retry:"
	samplingRetry   = "stream disconnected - retrying sampling request ("
	compactionRetry = "remote compaction v2 stream failed; retrying request after delay"
	retryBufferSize = 8
)

var (
	ansiSequence = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\)|[@-_])`)
	retryHeader  = regexp.MustCompile(`^\s*\S+\s+(\S+)\s+(?:[^\s{}]+\{[^{}\r\n]*\}:\s*)*` + retryTarget + `\s*`)
	retryTurnID  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	statusCode   = regexp.MustCompile(`\blast status: ([0-9]{3})\b`)
)

func parseRetryObservation(line string, observedAt time.Time) (RetryObservation, string) {
	if !strings.Contains(line, "codex_core") {
		return RetryObservation{}, ""
	}
	line = ansiSequence.ReplaceAllString(line, "")
	header := retryHeader.FindStringSubmatchIndex(line)
	if header == nil {
		return RetryObservation{}, ""
	}
	event := line[header[1]:]
	if strings.HasPrefix(event, compactionRetry) {
		return RetryObservation{}, "compaction"
	}
	if line[header[2]:header[3]] != "WARN" {
		return RetryObservation{}, "level"
	}
	if !strings.HasPrefix(event, samplingRetry) {
		return RetryObservation{}, "message"
	}
	summary, fields, ok := strings.Cut(event[len(samplingRetry):], ")... ")
	if !ok {
		return RetryObservation{}, "message"
	}
	counts, delayText, ok := strings.Cut(summary, " in ")
	if !ok {
		return RetryObservation{}, "delay"
	}
	delay, err := time.ParseDuration(strings.ReplaceAll(delayText, "µs", "us"))
	if err != nil || delay < 0 {
		return RetryObservation{}, "delay"
	}

	// tracing writes these explicit event fields after the message and puts
	// sampling_error last. Its free text must never supply the turn identity.
	turn, fields, _ := strings.Cut(fields, " ")
	turnID, ok := strings.CutPrefix(turn, "turn_id=")
	if !ok || !retryTurnID.MatchString(turnID) {
		return RetryObservation{}, "turn_id"
	}
	retries, fields, _ := strings.Cut(fields, " ")
	attempt, err := strconv.Atoi(strings.TrimPrefix(retries, "retries="))
	if !strings.HasPrefix(retries, "retries=") || err != nil || attempt <= 0 {
		return RetryObservation{}, "retries"
	}
	maximum, fields, _ := strings.Cut(fields, " ")
	maxRetries, err := strconv.Atoi(strings.TrimPrefix(maximum, "max_retries="))
	if !strings.HasPrefix(maximum, "max_retries=") || err != nil || maxRetries < attempt {
		return RetryObservation{}, "max_retries"
	}
	if counts != strconv.Itoa(attempt)+"/"+strconv.Itoa(maxRetries) {
		return RetryObservation{}, "retry_counts"
	}
	samplingError, ok := strings.CutPrefix(fields, "sampling_error=")
	if !ok || strings.TrimSpace(samplingError) == "" {
		return RetryObservation{}, "sampling_error"
	}
	status := 0
	if match := statusCode.FindStringSubmatch(samplingError); match != nil {
		status, _ = strconv.Atoi(match[1])
	}
	return RetryObservation{
		TurnID: turnID, Attempt: attempt, MaxRetries: maxRetries,
		Delay: delay, HTTPStatus: status, ObservedAt: observedAt,
	}, ""
}

type retrySubscriptions struct {
	mu         sync.Mutex
	byTurn     map[string]map[chan RetryObservation]struct{}
	unreadable sync.Once
}

// Subscribe registers a buffered sampling retry channel for turnID. Cancel
// removes this subscription and closes its channel. It is safe to call twice.
func (c *Conn) Subscribe(turnID string) (<-chan RetryObservation, func()) {
	ch := make(chan RetryObservation, retryBufferSize)
	s := &c.retries
	s.mu.Lock()
	if s.byTurn == nil {
		s.byTurn = make(map[string]map[chan RetryObservation]struct{})
	}
	if s.byTurn[turnID] == nil {
		s.byTurn[turnID] = make(map[chan RetryObservation]struct{})
	}
	s.byTurn[turnID][ch] = struct{}{}
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		subs := s.byTurn[turnID]
		if _, active := subs[ch]; active {
			delete(subs, ch)
			close(ch)
			if len(subs) == 0 {
				delete(s.byTurn, turnID)
			}
		}
	}
}

func (c *Conn) observeStderrRetry(line string, observedAt time.Time) {
	observation, cause := parseRetryObservation(line, observedAt)
	switch {
	case cause == "compaction":
		slog.Debug("codex_retry_compaction_ignored", "module", "provider.codex", "pid", c.PID(), "line_bytes", len(line))
	case cause != "":
		c.retries.unreadable.Do(func() {
			slog.Warn("codex_retry_cause_unreadable", "module", "provider.codex", "pid", c.PID(), "line_bytes", len(line), "cause", cause)
		})
	case observation.TurnID != "":
		c.publishRetry(observation)
	}
}

func (c *Conn) publishRetry(observation RetryObservation) {
	s := &c.retries
	s.mu.Lock()
	subs := s.byTurn[observation.TurnID]
	count := len(subs)
	dropped := 0
	for ch := range subs {
		select {
		case ch <- observation:
		default:
			dropped++
		}
	}
	s.mu.Unlock()
	if count == 0 {
		slog.Debug("codex_retry_no_subscriber", "module", "provider.codex", "pid", c.PID(), "attempt", observation.Attempt)
	}
	if dropped != 0 {
		slog.Warn("codex_retry_buffer_full", "module", "provider.codex", "pid", c.PID(),
			"attempt", observation.Attempt, "buffer_capacity", retryBufferSize, "dropped", dropped)
	}
}
