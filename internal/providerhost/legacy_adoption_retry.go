package providerhost

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
)

func (s *StartupSession) startLegacyAdoption() {
	s.mu.Lock()
	if s.adoptionRunning || s.status.Phase == "closed" {
		s.mu.Unlock()
		return
	}
	s.adoptionRunning = true
	s.mu.Unlock()
	go func() {
		defer func() { s.mu.Lock(); s.adoptionRunning = false; s.mu.Unlock() }()
		retryCtx, cancel := context.WithCancel(s.ctx)
		defer cancel()
		interval := time.Second
		var wait legacyAdoptionWait
		for {
			if retryCtx.Err() != nil || s.resources.Runtime.Diagnostics().Closed {
				return
			}
			complete, failure, err := AdoptLegacySources(retryCtx, s.resources, s.authority, s.endpoint, s.log)
			if retryCtx.Err() != nil {
				return
			}
			if err != nil {
				failure = startupCause(err)
				diag.LogRetried(s.log, "legacy adoption retry pending", "module", "providerhost", "cause", failure,
					"effect", "legacy accounts are not adopted yet; Gormlin keeps retrying", "next_retry_ms", interval.Milliseconds())
			}
			if failure != "" {
				wait.failed(s.log, failure, interval)
			} else {
				wait.worked(s.log)
			}
			if complete && err == nil {
				return
			}
			select {
			case <-retryCtx.Done():
				return
			case <-time.After(interval):
			}
			if interval < 30*time.Second {
				interval *= 2
				if interval > 30*time.Second {
					interval = 30 * time.Second
				}
			}
		}
	}()
}

// legacyAdoptionWarnAfter is how many passes in a row fail before the one
// WARN that says legacy adoption keeps failing.
const legacyAdoptionWarnAfter = 3

// legacyAdoptionWait is the retry loop's failing wait: the passes that failed
// (a pass error, or a ref that failed in it) since the last pass with no
// failure, with the first and last cause. Each failed pass already wrote its
// INFO line with its cause (logLegacyAdoption, the pending line); the wait
// adds one WARN once it failed legacyAdoptionWarnAfter passes in a row, and
// no more until it ends, whatever the later causes, and the recovered
// receipt when a pass has no failure. Both are written at every level
// (diag.LogRetryWarn, diag.LogDurable).
type legacyAdoptionWait struct {
	count       int
	warned      bool
	first, last string
}

func (w *legacyAdoptionWait) failed(log *slog.Logger, cause string, next time.Duration) {
	w.count++
	w.last = cause
	if w.count == 1 {
		w.first = cause
	}
	if w.warned || w.count < legacyAdoptionWarnAfter {
		return
	}
	w.warned = true
	diag.LogRetryWarn(log, "legacy adoption still failing", "module", "providerhost", "failed_passes", w.count, "first_cause", w.first,
		"cause", cause, diag.KeyWillRetry, true, "next_retry_ms", next.Milliseconds(),
		"effect", "legacy credentials are not carried into the new account model until a pass adopts them; Gormlin keeps retrying")
}

func (w *legacyAdoptionWait) worked(log *slog.Logger) {
	if w.count == 0 {
		return
	}
	diag.LogDurable(log, "legacy adoption retry recovered", "module", "providerhost", "receipt", true, "failed_passes", w.count,
		"warned", w.warned, "first_cause", w.first, "last_cause", w.last)
	*w = legacyAdoptionWait{}
}

// Only an empty, legacy-imported installation placeholder is filled by discovery.
// An operator's installation choice is never replaced by an ambient one.
func refreshLegacyExecutable(desired *providerconfig.Desired, reference string, log *slog.Logger, operation string) {
	for i, route := range desired.Routes {
		if route.CredentialID != reference || route.TypeID != providerconfig.RouteTypeOpenAISubscriptionAppServer {
			continue
		}
		var settings processRouteSettings
		if json.Unmarshal(route.Settings, &settings) != nil || settings.SchemaVersion != 1 || settings.Installation != nil {
			continue
		}
		found := locateCodexExecutable(log, operation)
		if found.Path == "" {
			continue
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(route.Settings, &fields) != nil {
			continue
		}
		fields["installation"], _ = json.Marshal(found.Installation)
		raw, _ := json.Marshal(fields)
		desired.Routes[i].Settings = raw
	}
}
