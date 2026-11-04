package providerhost

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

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
		warned := false
		for {
			if retryCtx.Err() != nil || s.resources.Runtime.Diagnostics().Closed {
				return
			}
			complete, err := AdoptLegacySources(retryCtx, s.resources, s.authority, s.endpoint, s.log)
			if retryCtx.Err() != nil {
				return
			}
			if complete && err == nil {
				if warned {
					s.log.Info("legacy adoption retry recovered", "module", "providerhost", "receipt", true)
				}
				return
			}
			if err != nil {
				level := slog.LevelDebug
				if !warned {
					level, warned = slog.LevelWarn, true
				}
				s.log.Log(retryCtx, level, "legacy adoption retry pending", "module", "providerhost", "cause", startupCause(err), "effect", "legacy accounts are not adopted yet; Gormlin keeps retrying", "next_retry_ms", interval.Milliseconds())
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
