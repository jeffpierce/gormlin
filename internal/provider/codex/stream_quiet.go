package codex

import (
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
)

// retrySource is the managed transport when its app-server's stderr carries
// codex's responses_retry line (managedprocess/retry_tracing.go).
type retrySource interface {
	SubscribeRetry(turnID string) (<-chan appserver.RetryObservation, func())
}

// subscribeRetries returns the bound turn's retry observations. A nil channel
// is never ready in a select, so a transport without the source just leaves
// the quiet timer as the only signal; the Debug line says why.
func (e turnEmitter) subscribeRetries() (<-chan appserver.RetryObservation, func()) {
	source, ok := e.a.transport.(retrySource)
	if !ok || e.session.ProviderTurnID == "" {
		e.log.Debug("codex: retry cause unavailable for turn", e.coordinates("reason", "no_retry_source")...)
		return nil, func() {}
	}
	ch, cancel := source.SubscribeRetry(e.session.ProviderTurnID)
	if ch == nil {
		e.log.Debug("codex: retry cause unavailable for turn", e.coordinates("reason", "subscription_refused")...)
	}
	return ch, cancel
}

func retryCauseOf(o appserver.RetryObservation) retryCause {
	return retryCause{Attempt: o.Attempt, MaxAttempts: o.MaxRetries, Delay: o.Delay, HTTPStatus: o.HTTPStatus, ObservedAt: o.ObservedAt}
}

const (
	quietThreshold   = 30 * time.Second
	quietTickCadence = 5 * time.Second
)

type retryCause struct {
	Attempt     int
	MaxAttempts int
	Delay       time.Duration
	HTTPStatus  int // Zero when unknown.
	ObservedAt  time.Time
}

// quietWatch belongs to one awaitTurn loop. The caller owns the clock, ticker,
// and sequence, and calls every method from that loop.
type quietWatch struct {
	lastProgress time.Time
	card         statusCard
	retryNote    string
	retryLogged  bool
}

func newQuietWatch(startedAt time.Time) quietWatch {
	return quietWatch{lastProgress: startedAt}
}

// progressed resets the quiet clock on model output. Call it at tool
// completion too so time spent waiting on a tool does not count as quiet.
func (w *quietWatch) progressed(e turnEmitter, now time.Time) error {
	quietFor := now.Sub(w.lastProgress)
	w.lastProgress = now
	w.retryNote = ""
	if !w.card.open {
		return nil
	}
	return w.close(e, quietFor, "model_progress",
		fmt.Sprintf("OpenAI responded after %s of quiet.", quietDuration(quietFor)))
}

func (w *quietWatch) tick(e turnEmitter, now time.Time, toolInFlight bool) error {
	if toolInFlight {
		return nil
	}
	quietFor := now.Sub(w.lastProgress)
	if !w.card.open {
		if quietFor < quietThreshold {
			return nil
		}
		return w.open(e, quietFor, "quiet_threshold")
	}
	note := "No output for " + quietDuration(quietFor)
	if w.retryNote != "" {
		note += ". " + w.retryNote
	}
	return e.a.noteStatusCard(e.sink, e.seq, e.messageID, &w.card, note)
}

// noteRetry can open the card before the quiet threshold once Codex reports
// a retry. Keep the latest cause visible when tick replaces the progress note.
func (w *quietWatch) noteRetry(e turnEmitter, cause retryCause) error {
	retryAt := cause.ObservedAt.Add(cause.Delay).Local()
	if !w.retryLogged {
		e.log.Info("codex: OpenAI retry reported", e.coordinates("receipt", true,
			"attempt", cause.Attempt, "max", cause.MaxAttempts, "delay_ms", cause.Delay.Milliseconds(),
			"http_status", cause.HTTPStatus, "retry_at", retryAt)...)
		w.retryLogged = true
	}
	if !w.card.open {
		if err := w.open(e, cause.ObservedAt.Sub(w.lastProgress), "retry_reported"); err != nil {
			return err
		}
	}
	attempt := fmt.Sprintf("retry %d", cause.Attempt)
	if cause.MaxAttempts > 0 {
		attempt += fmt.Sprintf(" of %d", cause.MaxAttempts)
	}
	note := fmt.Sprintf("%s at %s", attempt, retryAt.Format("3:04:05 PM"))
	if cause.HTTPStatus != 0 {
		note = fmt.Sprintf("OpenAI returned %d - %s", cause.HTTPStatus, note)
	} else {
		note = "OpenAI " + note
	}
	if err := e.a.noteStatusCard(e.sink, e.seq, e.messageID, &w.card, note); err != nil {
		return err
	}
	w.retryNote = note
	return nil
}

// settle closes an open card before the caller emits the turn's terminal frame.
func (w *quietWatch) settle(e turnEmitter, now time.Time) error {
	if !w.card.open {
		return nil
	}
	return w.close(e, now.Sub(w.lastProgress), "turn_ended", "Turn ended while waiting on OpenAI.")
}

func (w *quietWatch) open(e turnEmitter, quietFor time.Duration, reason string) error {
	quietSince := w.lastProgress.Format(time.RFC3339)
	if err := e.a.openStatusCard(e.sink, e.seq, e.messageID, &w.card, statusCardID("codex-quiet"),
		"Waiting on OpenAI", map[string]any{"quiet_since": quietSince}); err != nil {
		return err
	}
	e.log.Info("codex: OpenAI wait opened", e.coordinates("receipt", true,
		"reason", reason, "quiet_since", quietSince, "quiet_ms", quietFor.Milliseconds())...)
	return nil
}

func (w *quietWatch) close(e turnEmitter, quietFor time.Duration, reason, result string) error {
	if err := e.a.closeStatusCard(e.sink, e.seq, e.messageID, &w.card, result); err != nil {
		return err
	}
	e.log.Info("codex: OpenAI wait closed", e.coordinates("receipt", true,
		"reason", reason, "quiet_ms", quietFor.Milliseconds())...)
	return nil
}

func quietDuration(d time.Duration) string {
	seconds := int64(d / time.Second)
	return fmt.Sprintf("%d:%02d", seconds/60, seconds%60)
}
