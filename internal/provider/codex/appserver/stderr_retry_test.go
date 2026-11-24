package appserver

import (
	"strings"
	"testing"
	"time"
)

const (
	recordedTurnID = "01a20baf-4d94-7b02-a1fc-f470e37f4a8d"
	recordedSpans  = `session_loop{thread_id=01a20baa-72c2-7bb3-8367-3fbdbeb41d24}:submission_dispatch{otel.name="op.dispatch.turn_input" submission.id="01a20baf-4d94-7b02-a1fc-f470e37f4a8d" codex.op="turn_input"}:codex.turn_input{conversation.id=01a20baa-72c2-7bb3-8367-3fbdbeb41d24 turn.id="01a20baf-4d94-7b02-a1fc-f470e37f4a8d"}:turn{otel.name="session_task.turn" thread.id=01a20baa-72c2-7bb3-8367-3fbdbeb41d24 turn.id="01a20baf-4d94-7b02-a1fc-f470e37f4a8d" model=gpt-6.2-sol codex.turn.reasoning_effort=high}:`
	recordedEvent  = "stream disconnected - retrying sampling request (1/5 in 232.996673s)... turn_id=" + recordedTurnID + " retries=1 max_retries=5 sampling_error=exceeded retry limit, last status: 429 Too Many Requests"
	recordedHeader = "2026-11-24T03:52:47.003327Z  WARN " + recordedSpans + " codex_core::responses_retry: "
)

func TestParseStderrRetryObservation(t *testing.T) {
	observedAt := time.Unix(123, 0)
	want := RetryObservation{TurnID: recordedTurnID, Attempt: 1, MaxRetries: 5, Delay: 232*time.Second + 996673*time.Microsecond, HTTPStatus: 429, ObservedAt: observedAt}
	plain := recordedHeader + recordedEvent
	colored := "\x1b[2m2026-11-24T03:52:47.003327Z\x1b[0m \x1b[33m WARN\x1b[0m " +
		"\x1b[1m" + recordedSpans + "\x1b[0m \x1b[2mcodex_core::responses_retry:\x1b[0m " +
		strings.Replace(recordedEvent, " turn_id=", " \x1b[3mturn_id\x1b[0m=", 1)
	for _, line := range []string{plain, colored} {
		if got, cause := parseRetryObservation(line, observedAt); got != want || cause != "" {
			t.Errorf("parsed observation = %+v, cause = %q, want %+v", got, cause, want)
		}
	}

	for duration, wantDelay := range map[string]time.Duration{
		"5s": 5 * time.Second, "1.5ms": 1500 * time.Microsecond, "800µs": 800 * time.Microsecond, "12ns": 12 * time.Nanosecond,
	} {
		line := strings.Replace(plain, "232.996673s", duration, 1)
		line = strings.Replace(line, "exceeded retry limit, last status: 429 Too Many Requests", "connection closed", 1)
		if got, cause := parseRetryObservation(line, observedAt); got.Delay != wantDelay || got.HTTPStatus != 0 || cause != "" {
			t.Errorf("parsed %s as %+v, cause = %q", duration, got, cause)
		}
	}

	compaction := recordedHeader + "remote compaction v2 stream failed; retrying request after delay compact_error=stream closed"
	for _, tc := range []struct{ line, cause string }{
		{compaction, "compaction"},
		{strings.Replace(plain, "turn_id=", "wrong_field=", 1), "turn_id"},
		{strings.Replace(plain, " WARN ", " INFO ", 1), "level"},
		{strings.Replace(plain, "codex_core::responses_retry:", "another_target: codex_core::responses_retry:", 1), ""},
	} {
		if got, cause := parseRetryObservation(tc.line, observedAt); got != (RetryObservation{}) || cause != tc.cause {
			t.Errorf("unexpected observation %+v or cause %q, want cause %q", got, cause, tc.cause)
		}
	}
}

func TestStderrRetrySubscription(t *testing.T) {
	c := &Conn{}
	first, cancelFirst := c.Subscribe(recordedTurnID)
	second, cancelSecond := c.Subscribe(recordedTurnID)
	defer cancelSecond()
	other, cancelOther := c.Subscribe("other-turn")
	defer cancelOther()

	line := recordedHeader + recordedEvent + "\n"
	before := time.Now()
	drained := make(chan struct{})
	go func() {
		c.drainStderr(strings.NewReader(strings.Repeat(line, retryBufferSize+1)))
		close(drained)
	}()
	select {
	case <-drained:
	case <-time.After(time.Second):
		t.Fatal("stderr drain blocked on a full retry subscription")
	}
	for _, ch := range []<-chan RetryObservation{first, second} {
		if len(ch) != retryBufferSize {
			t.Fatalf("subscriber received %d observations, want %d", len(ch), retryBufferSize)
		}
		got := <-ch
		if got.TurnID != recordedTurnID || got.HTTPStatus != 429 || got.ObservedAt.Before(before) {
			t.Fatalf("unexpected delivered observation: %+v", got)
		}
	}
	if len(other) != 0 {
		t.Fatal("another turn received the retry")
	}

	cancelFirst()
	cancelFirst()
	for range first {
	}
	c.drainStderr(strings.NewReader(line))
	if len(second) != retryBufferSize {
		t.Fatal("cancel affected another subscriber for the same turn")
	}
}
