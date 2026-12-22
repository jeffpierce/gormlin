package managedprocess

import (
	"context"
	"encoding/json"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/procspawn"
	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedhome"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Admission comes only from a qualified route/account and credential binding.
// Opening is an operation effect; candidate preparation must not call it.
type Admission struct {
	AccountID seam.OpaqueID
	Binding   credentialauthority.PreparedBindingView
}

func (l *Launcher) Open(ctx context.Context, home *managedhome.Home, admission Admission, purpose managedhome.Purpose) (*Process, error) {
	return l.open(ctx, home, admission, purpose, false)
}

// OpenShared is the broker-only opener. It owns the same exact home lease and
// captured authentication as Open, but enables shared transport semantics.
func (l *Launcher) OpenShared(ctx context.Context, home *managedhome.Home, admission Admission, purpose managedhome.Purpose) (*Process, error) {
	return l.open(ctx, home, admission, purpose, true)
}

func (l *Launcher) open(ctx context.Context, home *managedhome.Home, admission Admission, purpose managedhome.Purpose, shared bool) (*Process, error) {
	if l == nil || home == nil || ctx == nil || ctx.Err() != nil {
		return nil, failure("open_context_invalid")
	}
	if l.resolveBinary != nil {
		fixed, err := l.Snapshot()
		if err != nil {
			return nil, err
		}
		return fixed.open(ctx, home, admission, purpose, shared)
	}
	affinity := home.Affinity()
	view := admission.Binding
	credential, ok := view.Credential.(seam.CodexProtocolCredential)
	if affinity.Validate() != nil || affinity.AccountID != admission.AccountID || !ok || credential == nil || view.CredentialReference == "" || credential.ReferenceID() != view.CredentialReference || view.CredentialGeneration <= 0 || credential.Generation() != view.CredentialGeneration || credential.AuthClass() != seam.AuthClassSubscriptionOAuth || view.ExpectedAuthClass != seam.AuthClassSubscriptionOAuth || credential.SourceIdentity() == "" {
		return nil, failure("admission_affinity_mismatch")
	}
	if err := checkBinary(l.binary); err != nil {
		return nil, err
	}
	identity := dispatchIdentityFrom(ctx)
	releaseSlot, err := home.AcquireDispatchSlot(ctx, identity.operation, identity.trace)
	if err != nil {
		return nil, err
	}
	keepSlot := false
	cleanupUncertain := false
	defer func() {
		if !keepSlot {
			releaseSlot(cleanupUncertain)
		}
	}()
	lease, err := home.AcquireAtomicJob(ctx, purpose)
	if err != nil {
		return nil, err
	}
	p := &Process{lease: lease, releaseSlot: releaseSlot, affinity: affinity, log: l.log, events: make(chan Event, 128), failed: make(chan struct{}), done: make(chan struct{}), stopping: make(chan struct{}), shared: shared}
	defer func() {
		if !keepSlot {
			p.closed.Store(true)
			p.releaseQueuedEvents()
		}
	}()
	openCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	watchDone := make(chan struct{})
	defer close(watchDone)
	go func() {
		select {
		case <-p.failed:
			cancel()
		case <-watchDone:
		}
	}()
	env, rustLog := withRetryTracing(codexChildEnvironment(l.env, filepath.Dir(l.binary), home.Path()))
	scratch, err := procspawn.WorkerTempRoot()
	if err != nil {
		return nil, err
	}
	env = procspawn.WorkerTempEnv(env, scratch)
	startedIdentity := appserver.ProcessIdentity{}
	conn, err := appserver.Dial(openCtx, appserver.Options{Binary: l.binary, CommandBinary: l.launchBinary, CommandPrefix: append([]string(nil), l.launchPrefix...), Dir: home.Path(), Env: env, RequireProcessTree: true, ProcessTreeName: lease.JobName(), OnProcessStarted: func(id appserver.ProcessIdentity) error {
		l.log.Info("codex_retry_tracing_configured", "module", "provider.codex.managed", "receipt", true,
			"pid", id.PID, "rust_log", rustLog)
		if err := lease.ObserveProcessIdentity(id.PID, id.CreationToken); err != nil {
			return err
		}
		if err := home.RecordProcessLaunch(managedhome.ProcessLaunch{Executable: l.binary, Fingerprint: l.Fingerprint(),
			OperationID: identity.operation, TraceID: identity.trace, Purpose: string(purpose), PID: id.PID, CreationToken: id.CreationToken}); err != nil {
			return err
		}
		startedIdentity = id
		return nil
	}, ClientName: "gormlin-managed", ClientVersion: l.version, SharedParticipants: shared, Capabilities: &appserver.Capabilities{ExperimentalAPI: true}, OnNotification: func(method string, params json.RawMessage) { p.enqueue(method, params, false) }, OnToolCall: func(params json.RawMessage, reply func(any, error)) bool {
		return p.enqueueToolCall(params, reply)
	}, OnServerRequest: func(method string, params json.RawMessage) (any, error) {
		// Nothing is auto-answered: approvals and elicitations are deferred to the
		// adapter below, which holds the conversation tier. Reaching here means
		// the method is unknown or could not be queued, so it is refused.
		p.enqueueRequest(method, params, true, true, "refused_unsupported_or_unqueued", nil)
		p.log.Warn("Codex app-server request refused", "module", "provider.codex.managed",
			"method", method, "deferred_method", appserver.IsDeferredServerRequest(method),
			"cause_type", "server_request_unsupported_or_unqueued", "effect", "request answered with an error")
		return nil, failure("server_request_unsupported")
	}, OnDeferredServerRequest: func(method string, params json.RawMessage, reply func(any, error)) bool {
		return appserver.IsDeferredServerRequest(method) &&
			p.enqueueRequest(method, params, true, false, "pending_adapter_decision", reply)
	}})
	if err != nil {
		p.closed.Store(true)
		if appserver.IsCleanupUncertain(err) {
			cleanupUncertain = true
			_ = lease.Abandon()
			return nil, failure("process_cleanup_unconfirmed")
		}
		if lease.Release() != nil {
			cleanupUncertain = true
			_ = lease.Abandon()
			return nil, failure("home_release_failed")
		}
		return nil, failure("process_open_failed")
	}
	p.pid = conn.PID()
	p.userAgent = conn.Init.UserAgent
	p.launchedFiles, p.launchedFilesErr = conn.LaunchedFiles()
	closeFailed := func(cause string) (*Process, error) {
		p.closed.Store(true)
		if conn.Close() != nil {
			cleanupUncertain = true
			_ = lease.Abandon()
			return nil, failure("process_cleanup_unconfirmed")
		}
		if lease.Release() != nil {
			cleanupUncertain = true
			_ = lease.Abandon()
			return nil, failure("home_release_failed")
		}
		return nil, failure(cause)
	}
	if p.pid <= 0 || startedIdentity.CreationToken == "" || conn.ProcessIdentity() != startedIdentity {
		return closeFailed("process_observation_failed")
	}
	gate, err := appserver.NewCapturedAuthSession(conn, home.Path())
	if err != nil {
		return closeFailed("home_auth_gate_failed")
	}
	p.gate = gate
	p.subscribeRetry = conn.Subscribe
	if err = credential.ApplyCodexAuth(openCtx, gate); err != nil {
		cause := signInCause(err)
		l.log.Warn("managed Codex sign-in could not be applied", "module", "provider.codex.managed", "home_id", affinity.HomeID,
			"pid", p.pid, "credential_source", credential.SourceIdentity(), "sign_in_cause", cause, "gate_state", gate.State())
		_, closeErr := closeFailed("authentication_failed")
		return nil, signInFailure(closeErr, cause)
	}
	select {
	case <-p.failed:
		return closeFailed("notification_overflow")
	default:
	}
	if gate.State() != appserver.AuthStateReady || openCtx.Err() != nil {
		return closeFailed("authentication_invalidated")
	}
	l.log.Info("managed Codex process ready", "module", "provider.codex.managed", "home_id", affinity.HomeID, "pid", p.pid,
		"executable", l.binary, "launch_fingerprint", l.Fingerprint(), "operation_id", identity.operation, "trace_id", identity.trace,
		"credential_reference", string(view.CredentialReference), "credential_generation", view.CredentialGeneration)
	go func() {
		select {
		case <-p.failed:
		case <-conn.Done():
		case <-p.done:
			return
		}
		_ = p.Close()
	}()
	keepSlot = true
	return p, nil
}
