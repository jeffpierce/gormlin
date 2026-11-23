package dag

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The timer wakes the executor when a wait is over, and nothing polls.
func TestTransientWaitArmsAWake(t *testing.T) {
	prev := transientLadder
	transientLadder = []time.Duration{30 * time.Millisecond}
	t.Cleanup(func() { transientLadder = prev })
	f := newRetryFixture(t)
	woke := make(chan struct{}, 4)
	f.s.SetDispatchStallWake(func() { woke <- struct{}{} })
	f.s.admitTask(f.ctx, f.producer(), f.run, "task", false)
	if err := f.s.mutate(f.run, func(r *runDoc) error {
		task := r.task("task")
		a := r.currentAttempt(task)
		a.State = "failed"
		scheduleTransientWait(f.s.log, r, task, a, "ERR-PROVIDER-REJECTED: overloaded_error", "")
		r.touch()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.s.armTransientRetries(f.run)
	f.s.armTransientRetries(f.run) // armed once: a second pass arms nothing more
	select {
	case <-woke:
	case <-time.After(5 * time.Second):
		t.Fatal("the executor was not woken when the wait was over")
	}
	select {
	case <-woke:
		t.Fatal("one wait, one wake")
	case <-time.After(400 * time.Millisecond):
	}
}

func TestTransientProviderFailureClassification(t *testing.T) {
	typed := func(phase seam.Phase, retry seam.Retryability, pres seam.Presentation, code seam.Code, status, kind string) *seam.TypedError {
		return &seam.TypedError{Code: code, Phase: phase, Retryability: retry, Presentation: pres, UnderlyingCause: seam.UnderlyingCause{ProviderStatus: status, Type: kind}}
	}
	for name, tc := range map[string]struct {
		err  *seam.TypedError
		want bool
	}{
		"anthropic overloaded":        {overloaded(), true},
		"rate limited":                {typed(seam.PhaseProvider, seam.RetrySafeAfterBackoff, seam.PresentationTransient, seam.CodeRateLimited, "429", "rate_limited"), true},
		"anthropic transport":         {typed(seam.PhaseTransport, seam.RetrySafeAfterBackoff, seam.PresentationTransient, seam.CodeRouteUnavailable, "", "transport_error"), true},
		"gemini 503, cause-dependent": {typed(seam.PhaseProvider, seam.RetryCauseDependent, seam.PresentationTransient, seam.CodeProviderRejected, "", "unavailable"), true},
		"openai-compatible 502":       {typed(seam.PhaseProvider, seam.RetryCauseDependent, seam.PresentationTransient, seam.CodeProviderRejected, "502", ""), true},
		"openai rate limit in stream": {typed(seam.PhaseProvider, seam.RetryCauseDependent, seam.PresentationTransient, seam.CodeRateLimited, "", "rate_limit_exceeded"), true},
		"unknown stream error":        {typed(seam.PhaseProvider, seam.RetryCauseDependent, seam.PresentationTransient, seam.CodeProviderRejected, "", "stream_error_event"), false},
		"bad request":                 {badRequest(), false},
		"binding changed":             {typed(seam.PhaseProvider, seam.RetrySafeAfterBackoff, seam.PresentationOperatorAttention, seam.CodeProviderRejected, "", "retry_binding_changed"), false},
		"local conversation busy":     {typed(seam.PhaseValidation, seam.RetrySafeAfterBackoff, seam.PresentationTransient, seam.CodeConversationBusy, "", "conversation_busy"), false},
		"history read":                {typed(seam.PhaseCommit, seam.RetrySafeAfterBackoff, seam.PresentationTransient, seam.CodeDispatchJournalFailed, "", "load_transcript_failed"), false},
		"nil":                         {nil, false},
	} {
		if got := transientProviderFailure(tc.err); got != tc.want {
			t.Errorf("%s: transient = %v, want %v", name, got, tc.want)
		}
	}
}
