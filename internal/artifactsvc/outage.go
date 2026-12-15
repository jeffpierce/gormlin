package artifactsvc

import (
	"log/slog"
	"sync"
	"time"
)

// Thresholds from the 2026-11-29 log ruling (gormlin:284): a refusal that
// clears by itself is not a WARN. Only the same engine failing again and again
// is: three failures in a row, or failing for 30 s without one success.
const (
	outageAttempts = 3
	outageDuration = 30 * time.Second
)

type outage struct {
	count  int
	since  time.Time
	warned bool
	code   string
}

// outageTracker keeps one record per preview engine. A success, or a failure
// that is the file's fault (the engine answered), ends the outage.
type outageTracker struct {
	log   *slog.Logger
	mu    sync.Mutex
	state map[string]*outage
}

// engineFailure reports whether err says the engine itself is unwell.
func engineFailure(err error) (string, bool) {
	if err == nil {
		return "", false
	}
	pe := asPreviewError(err)
	switch pe.Code {
	case CodeBusy, CodeCancelled, CodeStore, CodeObjectBad, CodeObjectGone:
		return "", false
	case CodePDFStartupFailed: // its startup owner already logged it at ERROR
		return "", false
	}
	if pe.fileCaused() {
		return "", false
	}
	return pe.Code, true
}

func (t *outageTracker) note(engine string, err error) {
	code, bad := engineFailure(err)
	now := time.Now()
	t.mu.Lock()
	o := t.state[engine]
	if !bad {
		recovered := o != nil && o.warned
		var failures int
		var cause string
		if o != nil {
			failures, cause = o.count, o.code
		}
		delete(t.state, engine)
		t.mu.Unlock()
		if recovered {
			t.log.Info("artifact preview engine recovered", "module", "artifacts", "receipt", true,
				"engine", engine, "failures", failures, "last_cause", cause)
		}
		return
	}
	if o == nil || o.code != code {
		o = &outage{since: now, code: code}
		t.state[engine] = o
	}
	o.count++
	due := !o.warned && (o.count >= outageAttempts || (o.count >= 2 && now.Sub(o.since) >= outageDuration))
	if due {
		o.warned = true
	}
	count, since := o.count, now.Sub(o.since)
	t.mu.Unlock()
	if due {
		t.log.Warn("artifact preview engine failing", "module", "artifacts", "engine", engine,
			"cause_code", code, "attempts", count, "failing_for_ms", since.Milliseconds(),
			"cause", err.Error(),
			"action", "previews of this type fail; open or download the file instead; restart Gormlin if it persists")
		return
	}
	t.log.Debug("artifact preview engine failure", "module", "artifacts", "engine", engine,
		"cause_code", code, "attempts", count, "cause", err.Error())
}
