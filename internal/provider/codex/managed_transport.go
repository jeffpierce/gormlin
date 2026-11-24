package codex

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// managedTransport adapts one already-authenticated managed process to the
// adapter's wire-shaped transport. Dial is intentionally unavailable: Open
// owns process creation, authentication, PID observation, and the home lease.
type managedEndpoint interface {
	Do(context.Context, string, any, any) error
	Notifications() <-chan managedprocess.Event
	Done() <-chan struct{}
	Failure() error
	PID() int
	Affinity() seam.NativeHomeAffinity
	Close() error
}

type managedTransport struct {
	process        managedEndpoint
	events         chan InboundMessage
	log            *slog.Logger
	bridgeDone     chan struct{}
	bridgeUsageErr error
	lateUsage      func(context.Context, managedprocess.Event) error
}

func newManagedTransport(process managedEndpoint, log *slog.Logger, late ...func(context.Context, managedprocess.Event) error) *managedTransport {
	transport := &managedTransport{process: process, events: make(chan InboundMessage, 128), log: log, bridgeDone: make(chan struct{})}
	if len(late) > 0 {
		transport.lateUsage = late[0]
	}
	go transport.bridge()
	return transport
}

func (t *managedTransport) bridge() {
	defer close(t.bridgeDone)
	defer close(t.events)
	if t == nil || t.process == nil {
		return
	}
	for {
		select {
		case <-t.process.Done():
			t.releaseQueuedEvents()
			return
		case event, open := <-t.process.Notifications():
			if !open {
				return
			}
			method, params := event.Method, event.Params
			if !event.Request {
				var ok bool
				method, params, ok = NormalizeNotification(method, params)
				if !ok {
					event.Release()
					t.log.Debug("managed Codex usage notification unqualified", "module", "provider.codex.managed", "pid", t.process.PID(), "cause_type", "usage_shape_unrecognized")
					continue
				}
			}
			message := InboundMessage{Method: method, Params: params, Request: event.Request,
				Answered: event.Answered, Decision: event.Decision, Reply: event.Reply, ReleasePayload: event.Release}
			select {
			case t.events <- message:
			case <-t.process.Done():
				// Preserve a notification removed from the participant queue but not delivered.
				t.retainUndeliveredUsage(message)
				t.releaseQueuedEvents()
				return
			}
		}
	}
}

func (t *managedTransport) releaseQueuedEvents() {
	for {
		select {
		case event, open := <-t.process.Notifications():
			if !open {
				return
			}
			method, params := event.Method, event.Params
			if !event.Request {
				method, params, _ = NormalizeNotification(method, params)
			}
			t.retainUndeliveredUsage(InboundMessage{Method: method, Params: params,
				Request: event.Request, ReleasePayload: event.Release})
		default:
			return
		}
	}
}

func (t *managedTransport) Dial(context.Context, []string) error {
	return managedFailure("managed_transport_redial_forbidden")
}

func (t *managedTransport) Do(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if t == nil || t.process == nil {
		return nil, managedFailure("managed_transport_missing")
	}
	if method == appserver.MethodTurnStart {
		wire, err := NormalizeTurnStartParams(params)
		if err != nil {
			return nil, err
		}
		model, effort := "", ""
		if wire.Model != nil {
			model = *wire.Model
		}
		if wire.Effort != nil {
			effort = *wire.Effort
		}
		t.log.Info("managed Codex turn/start prepared", "module", "provider.codex.managed", "receipt", true,
			"method", method, "thread_id", wire.ThreadID, "model", model,
			"effort_present", wire.Effort != nil, "native_effort", effort)
		var raw json.RawMessage
		if err := t.process.Do(ctx, method, wire, &raw); err != nil {
			return nil, t.rpcFailure(method, err)
		}
		return NormalizeTurnStartResult(raw)
	}
	var raw json.RawMessage
	if err := t.process.Do(ctx, method, params, &raw); err != nil {
		return nil, t.rpcFailure(method, err)
	}
	return raw, nil
}

func (t *managedTransport) Notifications() <-chan InboundMessage {
	if t == nil {
		return nil
	}
	return t.events
}

// SubscribeRetry observes retries when the managed endpoint supports stderr observations.
func (t *managedTransport) SubscribeRetry(turnID string) (<-chan appserver.RetryObservation, func()) {
	if t != nil {
		if source, ok := t.process.(interface {
			SubscribeRetry(string) (<-chan appserver.RetryObservation, func())
		}); ok {
			return source.SubscribeRetry(turnID)
		}
	}
	return nil, func() {}
}

func (t *managedTransport) Close() error {
	if t == nil || t.process == nil {
		return nil
	}
	cleanupErr := t.process.Close()
	return errors.Join(cleanupErr, t.process.Failure(), t.drainAdapterUsage())
}

func (t *managedTransport) rpcFailure(method string, err error) error {
	if method == appserver.MethodTurnStart {
		if rejection, ok := turnStartRejection(err); ok {
			t.log.Info("managed Codex turn/start rejected", "module", "provider.codex.managed", "receipt", true, "pid", t.process.PID(),
				"home_id", t.process.Affinity().HomeID, "reason", rejection.UnderlyingCause.Reason,
				"provider_status", rejection.UnderlyingCause.ProviderStatus, "no_effect", rejection.Phase == seam.PhaseValidation)
			return rejection
		}
	}
	if method == appserver.MethodThreadResume {
		if status, markers, ok := appserver.ResumeRejection(err); ok {
			t.log.Warn("managed Codex refused thread/resume", "module", "provider.codex.managed", "receipt", true, "pid", t.process.PID(),
				"home_id", t.process.Affinity().HomeID, "provider_status", status, "codex_error", strings.Join(markers, " "),
				"effect", "the earlier Codex thread is not continued; the turn imports the saved history once")
			return resumeRefusedFailure(status, markers)
		}
	}
	bounded := BoundedRPCError(err)
	cause, status := "rpc_failure", ""
	if typed, ok := managedTypedFailure(bounded); ok {
		cause, status = typed.UnderlyingCause.Type, typed.UnderlyingCause.ProviderStatus
	}
	t.log.Warn("managed Codex request failed", "module", "provider.codex.managed", "method", method, "pid", t.process.PID(), "home_id", t.process.Affinity().HomeID, "cause_type", cause, "provider_status", status, "effect", "request failed; the turn ends with an error")
	return bounded
}

// ServerUserAgent is the managed app-server's initialize userAgent, when the
// process reports one.
func (t *managedTransport) ServerUserAgent() string {
	if t == nil {
		return ""
	}
	process, ok := t.process.(interface{ UserAgent() string })
	if !ok {
		return ""
	}
	return process.UserAgent()
}

// ControlsLiveTurn preserves the broker's exact saved-operation fence.
func (t *managedTransport) ControlsLiveTurn() bool {
	if t == nil {
		return false
	}
	owner, ok := t.process.(interface{ ControlsLiveTurn() bool })
	return ok && owner.ControlsLiveTurn()
}
