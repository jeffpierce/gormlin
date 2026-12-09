package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedbroker"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedhome"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.NativeContextCompactor = (*ManagedAdapter)(nil)

// CompactContext requests provider-owned compaction on the exact accepted
// native thread. It creates no user turn and records no model usage attempt.
func (a *ManagedAdapter) CompactContext(ctx context.Context, req seam.DispatchRequest) (result seam.NativeContextCompactionResult, err error) {
	if a == nil || ctx == nil || ctx.Err() != nil || req.Continuation == nil || req.Continuation.Authorize == nil || req.Continuation.Decision.Session == nil {
		return result, managedFailure("context_compaction_session_missing")
	}
	source := *req.Continuation.Decision.Session
	if source.ProviderSessionID == "" || source.ProviderTurnID == "" || req.Command.OperationID == "" || req.Command.TraceID == "" ||
		req.Binding != a.binding || req.Continuation.Decision.NativeHome != a.affinity ||
		(a.routeModel && (req.RouteModel == nil || !req.RouteModel.RouteModelIntent.Complete() || !req.RouteModel.ProvenanceValid() || req.RouteModel.BindingProjection() != a.binding)) ||
		(!a.routeModel && req.RouteModel != nil) ||
		!managedCredentialMatchesRequest(req.Credential, a.admission.Binding, a.affinity) {
		return result, managedFailure("context_compaction_identity_mismatch")
	}
	ctx = managedprocess.WithDispatchIdentity(ctx, string(req.Command.OperationID), string(req.Command.TraceID))
	process, err := a.broker.Acquire(ctx, managedbroker.Spec{Home: a.home, Admission: a.admission, Binding: a.binding,
		RouteModel: req.RouteModel, OperationID: string(req.Command.OperationID), TraceID: string(req.Command.TraceID),
		Kind: managedhome.PurposeContextCompaction, ThreadID: source.ProviderSessionID, TurnID: source.ProviderTurnID})
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, process.Close()) }()
	reader := &Adapter{transport: managedCompactionReader{process: process}}
	read, readErr := reader.transport.Do(ctx, "thread/read", map[string]any{"threadId": source.ProviderSessionID, "includeTurns": false})
	remote := reader.inspectTip(ctx, read, false)
	if readErr != nil {
		remote.Failure = "thread_read_failed"
	}
	result, err = qualifyNativeCompactionDecision(ctx, req, source, a.affinity, remote)
	if err != nil {
		return result, err
	}
	effective := result.Decision
	if effective.Mode != seam.ContinuationResume {
		return result, nil
	}
	effective, ready, err := qualifyColdCompactionSession(ctx, req, source, process, a.log)
	if err != nil {
		return result, err
	}
	threadCompactionFor(req.ContextBudget).logSent(a.log, appserver.MethodThreadResume+" (host compaction)", source.ProviderSessionID)
	result.Decision = effective
	if !ready {
		return result, nil
	}
	callbacks := req.Continuation.NativeCompaction
	if callbacks == nil || callbacks.BeforeIssue == nil || callbacks.Refused == nil || callbacks.Interrupted == nil || callbacks.Confirmed == nil {
		return result, managedFailure("context_compaction_host_callbacks_missing")
	}
	if err := issueNativeCompaction(ctx, callbacks, effective, func() error {
		return process.Do(ctx, appserver.MethodThreadCompactStart, appserver.ThreadIDParams{ThreadID: source.ProviderSessionID}, nil)
	}); err != nil {
		return result, err
	}
	report := &hostCompactionReport{}
	observation, err := awaitNativeCompaction(ctx, source, process.Notifications(), process.Done(), process.Failure, report)
	if err != nil {
		report.logFailed(a.log, req, source, err)
		if retainErr := callbacks.Interrupted(ctx, nativeCompactionCause("terminal_unobserved", err)); retainErr != nil {
			err = errors.Join(err, fmt.Errorf("retain interrupted native compaction outcome: %w", retainErr))
		}
		return result, err
	}
	report.logCompleted(a.log, req, source, observation)
	if err = callbacks.Confirmed(ctx, effective, observation); err != nil {
		return result, fmt.Errorf("codex: compaction was correlated but host retention failed: %w", err)
	}
	result.Observation = &observation
	return result, nil
}

func issueNativeCompaction(ctx context.Context, callbacks *seam.NativeContextCompactionCallbacks,
	decision seam.ContinuationDecision, send func() error) error {
	if callbacks == nil || callbacks.BeforeIssue == nil || callbacks.Refused == nil || callbacks.Interrupted == nil || send == nil {
		return managedFailure("context_compaction_host_callbacks_missing")
	}
	if err := callbacks.BeforeIssue(ctx, decision); err != nil {
		return fmt.Errorf("codex: native compaction intent was not retained; RPC not sent: %w", err)
	}
	if err := send(); err != nil {
		state, cause := callbacks.Interrupted, nativeCompactionCause("rpc_outcome_unobserved", err)
		message := "thread/compact/start failed"
		if managedbroker.DefinitiveRefusal(err) {
			state, cause = callbacks.Refused, nativeCompactionCause("rpc_refused", err)
		} else {
			message = "thread/compact/start outcome was not observed"
		}
		if retainErr := state(ctx, cause); retainErr != nil {
			err = errors.Join(err, fmt.Errorf("retain native compaction outcome: %w", retainErr))
		}
		return fmt.Errorf("codex: %s: %w", message, err)
	}
	return nil
}

func qualifyNativeCompactionDecision(ctx context.Context, req seam.DispatchRequest, source seam.ProviderSession,
	affinity seam.NativeHomeAffinity, remote seam.RemoteContinuation) (seam.NativeContextCompactionResult, error) {
	var result seam.NativeContextCompactionResult
	if req.Continuation == nil || req.Continuation.Authorize == nil {
		return result, managedFailure("context_compaction_authority_missing")
	}
	effective, failure := req.Continuation.Authorize(ctx, remote)
	if failure != nil {
		return result, failure
	}
	if effective.NativeHome != affinity {
		return result, managedFailure("context_compaction_decision_home_mismatch")
	}
	switch effective.Mode {
	case seam.ContinuationImport, seam.ContinuationEmpty:
		if effective.Session != nil {
			return result, managedFailure("context_import_retained_stale_session")
		}
	case seam.ContinuationResume:
		if effective.Session == nil || effective.Session.ProviderSessionID != source.ProviderSessionID || effective.Session.ProviderTurnID != source.ProviderTurnID {
			return result, managedFailure("context_compaction_source_changed")
		}
	default:
		return result, managedFailure("context_compaction_decision_unqualified")
	}
	result.Decision = effective
	return result, nil
}

type managedCompactionReader struct{ process managedEndpoint }

func (r managedCompactionReader) Dial(context.Context, []string) error {
	return errors.New("compaction reader cannot dial")
}
func (r managedCompactionReader) Do(ctx context.Context, method string, params any) (json.RawMessage, error) {
	var raw json.RawMessage
	if err := r.process.Do(ctx, method, params, &raw); err != nil {
		return nil, err
	}
	return raw, nil
}
func (managedCompactionReader) Notifications() <-chan InboundMessage { return nil }
func (managedCompactionReader) Close() error                         { return nil }
func (r managedCompactionReader) ServerUserAgent() string {
	if p, ok := r.process.(interface{ UserAgent() string }); ok {
		return p.UserAgent()
	}
	return ""
}

// awaitNativeCompaction waits for Codex to finish the compaction turn. A turn
// that ends without a compaction item ends the wait with Codex's own error;
// report (may be nil) keeps what Codex said for the log.
func awaitNativeCompaction(ctx context.Context, source seam.ProviderSession, events <-chan managedprocess.Event, done <-chan struct{},
	failure func() error, report *hostCompactionReport) (seam.NativeContextCompactionObservation, error) {
	var observed seam.NativeContextCompactionObservation
	if report == nil {
		report = &hostCompactionReport{}
	}
	thread := source.ProviderSessionID
	terminal := map[string]string{}
	turnErrors := map[string]bool{}
	consume := func(event managedprocess.Event) (bool, error) {
		var p struct {
			ThreadID string `json:"threadId"`
			TurnID   string `json:"turnId"`
			Turn     struct {
				ID     string `json:"id"`
				Status string `json:"status"`
			} `json:"turn"`
			Item json.RawMessage `json:"item"`
		}
		if json.Unmarshal(event.Params, &p) != nil || p.ThreadID != thread {
			return false, nil
		}
		if p.TurnID == "" {
			p.TurnID = p.Turn.ID
		}
		if p.TurnID == "" {
			return false, nil
		}
		report.observe(event.Method, p.TurnID, event.Params)
		switch event.Method {
		case appserver.NotifTurnCompleted:
			terminal[p.TurnID] = p.Turn.Status
		case appserver.NotifError:
			turnErrors[p.TurnID] = true
		case appserver.NotifItemCompleted:
			var item struct{ ID, Type string }
			if json.Unmarshal(p.Item, &item) == nil && item.ID != "" && item.Type == appserver.ItemTypeContextCompaction {
				observed = seam.NativeContextCompactionObservation{Session: cloneObservedSession(source, p.TurnID), ItemID: item.ID, ObservedAt: time.Now().UTC()}
			}
		}
		if observed.ItemID == "" {
			// Codex reports a failed compaction as an error and ends the turn
			// without the item (codex-rs compact_remote_v2.rs).
			if status, ok := terminal[report.turn]; ok && report.turn != "" {
				return false, report.failure(status)
			}
			return false, nil
		}
		turnID := observed.Session.ProviderTurnID
		if turnErrors[turnID] {
			return false, report.failure("error")
		}
		if status, ok := terminal[turnID]; ok {
			if status != "completed" {
				return false, report.failure(status)
			}
			return true, nil
		}
		return false, nil
	}
	drain := func() (bool, error) {
		for {
			select {
			case event, ok := <-events:
				if !ok {
					return false, nil
				}
				complete, err := consume(event)
				event.Release()
				if complete || err != nil {
					return complete, err
				}
			default:
				return false, nil
			}
		}
	}
	for {
		select {
		case <-ctx.Done():
			if complete, err := drain(); complete || err != nil {
				return observed, err
			}
			return observed, ctx.Err()
		case <-done:
			if complete, err := drain(); complete || err != nil {
				return observed, err
			}
			if err := failure(); err != nil {
				return observed, err
			}
			return observed, errors.New("codex: compaction notification stream ended before completion")
		case event, ok := <-events:
			if !ok {
				return observed, errors.New("codex: compaction event stream closed before completion")
			}
			if complete, err := consume(event); complete || err != nil {
				event.Release()
				return observed, err
			}
			event.Release()
		}
	}
}

func nativeCompactionCause(kind string, err error) seam.UnderlyingCause {
	cause := seam.UnderlyingCause{Source: "provider.codex.compaction", Type: kind}
	var typed *seam.TypedError
	if errors.As(err, &typed) && typed != nil {
		status := typed.UnderlyingCause.ProviderStatus
		if len(status) <= 64 {
			cause.ProviderStatus = status
		}
	}
	return cause
}

func cloneObservedSession(source seam.ProviderSession, observedTurn string) seam.ProviderSession {
	out := source
	out.ProviderTurnID = observedTurn
	if source.ProviderGeneration != nil {
		generation := *source.ProviderGeneration
		out.ProviderGeneration = &generation
	}
	if source.StandingInstructions != nil {
		state := *source.StandingInstructions
		out.StandingInstructions = &state
	}
	return out
}
