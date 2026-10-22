package onboardinglocal

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type Error struct{ Cause, Message string }

func (e *Error) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return e.Cause
}

type operation struct {
	id, model, endpoint string
	pullModel           string
	kind, stage         string
	bindingID           string
	revision            uint64
	ctx                 context.Context
	cancel              context.CancelFunc
	seq                 uint64
	cancelRequested     bool
	lastProgress        time.Time
	view                seam.LocalModelOperation
	process             seam.JobProcess
	done                chan struct{}
}

type Manager struct {
	ctx                 context.Context
	stop                context.CancelFunc
	owner               seam.OpaqueID
	readConfig          seam.LocalModelConfig
	readEmbeddingConfig seam.LocalModelEmbeddingConfig
	targetReader        seam.LocalModelTargetReader
	installer           platformInstaller
	processLauncher     seam.JobProcessLauncher
	log                 *slog.Logger
	client              *http.Client
	downloadClient      *http.Client
	mu                  sync.Mutex
	seq                 uint64
	ops                 map[string]*operation
	ownedProcesses      map[seam.JobProcess]struct{}
	closed              bool
	wg                  sync.WaitGroup
}

func New(parent context.Context, owner seam.OpaqueID, readConfig seam.LocalModelConfig, log *slog.Logger) *Manager {
	if log == nil {
		log = slog.Default()
	}
	ctx, stop := context.WithCancel(parent)
	return &Manager{ctx: ctx, stop: stop, owner: owner, readConfig: readConfig, log: log,
		client:         &http.Client{Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		downloadClient: &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment}},
		installer:      newPlatformInstaller(), processLauncher: jobprocess.NewWithLogger(log),
		ops: make(map[string]*operation), ownedProcesses: make(map[seam.JobProcess]struct{})}
}

func (m *Manager) Owner() seam.OpaqueID { return m.owner }

func (m *Manager) SetTargetReader(reader seam.LocalModelTargetReader) { m.targetReader = reader }

func (m *Manager) SetEmbeddingSetupConfig(reader seam.LocalModelEmbeddingConfig) {
	m.readEmbeddingConfig = reader
}

func (m *Manager) SetProcessLauncher(launcher seam.JobProcessLauncher) {
	m.processLauncher = launcher
}

func (m *Manager) Read(ctx context.Context, operationID, bindingID string) (seam.LocalModelSnapshot, error) {
	if bindingID != "" && invalidToken(bindingID, 256) {
		return seam.LocalModelSnapshot{}, &Error{Cause: "invalid_request", Message: "The model binding id is invalid."}
	}
	if operationID != "" && invalidToken(operationID, 128) {
		return seam.LocalModelSnapshot{}, &Error{Cause: "invalid_request", Message: "The operation id is invalid."}
	}
	m.mu.Lock()
	operation := m.ops[operationID]
	wrongTarget := operation != nil && operation.bindingID != bindingID
	m.mu.Unlock()
	if wrongTarget {
		return seam.LocalModelSnapshot{}, &Error{Cause: "target_mismatch", Message: "The requested model binding does not match the retained operation."}
	}
	revision, endpoint, _, err := m.target(ctx, bindingID)
	if err != nil {
		if operation != nil {
			return m.targetUnavailable(operationID), nil
		}
		return seam.LocalModelSnapshot{}, err
	}
	return m.readInventory(ctx, operationID, localTarget{bindingID: bindingID, revision: revision, endpoint: endpoint})
}

func (m *Manager) StartPull(ctx context.Context, commandID string, expectedRevision uint64, model, bindingID string) (seam.LocalModelSnapshot, error) {
	if invalidToken(commandID, 128) || invalidToken(model, 256) || (bindingID != "" && invalidToken(bindingID, 256)) {
		return seam.LocalModelSnapshot{}, &Error{Cause: "invalid_request", Message: "Pull requires a bounded command id and model."}
	}
	pullModel := canonicalModel(model)
	if bindingID != "" {
		pullModel = model
	}
	if replay, err, ok := m.replay(ctx, commandID, expectedRevision, model, bindingID); ok {
		return replay, err
	}
	revision, endpoint, targetModel, err := m.target(ctx, bindingID)
	if err != nil {
		return seam.LocalModelSnapshot{}, err
	}
	if bindingID != "" && model != targetModel {
		return seam.LocalModelSnapshot{}, &Error{Cause: "target_model_mismatch", Message: "The requested model does not match the selected local binding."}
	}
	if _, err := endpointURL(endpoint, "/api/tags"); err != nil {
		return seam.LocalModelSnapshot{}, &Error{Cause: "invalid_endpoint", Message: "The configured local model endpoint is invalid."}
	}
	m.mu.Lock()
	if existing := m.ops[commandID]; existing != nil {
		if existing.model != model || existing.revision != expectedRevision || existing.bindingID != bindingID {
			m.mu.Unlock()
			return seam.LocalModelSnapshot{}, &Error{Cause: "command_conflict", Message: "That command id does not match its retained model and configuration revision."}
		}
		m.mu.Unlock()
		return m.Read(ctx, commandID, bindingID)
	}
	if m.closed {
		m.mu.Unlock()
		return seam.LocalModelSnapshot{}, &Error{Cause: "host_shutting_down", Message: "The local model host is shutting down."}
	}
	opCtx, cancel := context.WithCancel(m.ctx)
	m.seq++
	op := &operation{id: commandID, model: model, pullModel: pullModel, endpoint: endpoint, revision: revision, kind: "pull", stage: "pull", bindingID: bindingID, ctx: opCtx, cancel: cancel, seq: m.seq, done: make(chan struct{}),
		view: seam.LocalModelOperation{OperationID: commandID, Kind: "pull", Stage: "pull", ModelBindingID: bindingID, Model: model, Status: "queued", Endpoint: endpoint, ConfigRevision: revision, ObservedAt: now()}}
	m.ops[commandID] = op
	m.wg.Add(1)
	m.mu.Unlock()
	m.log.Info("onboarding local model pull accepted", "operation_id", commandID, "model", model, "endpoint", endpoint, "config_revision", revision, "receipt", true)
	go m.run(op)
	return m.snapshot(revision, endpoint, op), nil
}

func (m *Manager) replay(ctx context.Context, commandID string, expectedRevision uint64, model, bindingID string) (seam.LocalModelSnapshot, error, bool) {
	m.mu.Lock()
	existing := m.ops[commandID]
	if existing == nil {
		m.mu.Unlock()
		return seam.LocalModelSnapshot{}, nil, false
	}
	match := existing.model == model && existing.revision == expectedRevision && existing.bindingID == bindingID
	m.mu.Unlock()
	if !match {
		return seam.LocalModelSnapshot{}, &Error{Cause: "command_conflict", Message: "That command id does not match its retained model and configuration revision."}, true
	}
	snapshot, err := m.Read(ctx, commandID, bindingID)
	return snapshot, err, true
}

func (m *Manager) Cancel(ctx context.Context, operationID string) (seam.LocalModelSnapshot, error) {
	if invalidToken(operationID, 128) {
		return seam.LocalModelSnapshot{}, &Error{Cause: "invalid_request", Message: "Cancel requires an operation id."}
	}
	m.mu.Lock()
	op := m.ops[operationID]
	if op == nil {
		m.mu.Unlock()
		return seam.LocalModelSnapshot{}, &Error{Cause: "operation_not_found", Message: "The local model operation is unknown to this host."}
	}
	bindingID := op.bindingID
	setup := op.kind == "embedding_setup"
	active := op.view.Status != "succeeded" && op.view.Status != "failed" && op.view.Status != "cancelled"
	var process seam.JobProcess
	if active {
		process = op.process
		op.cancelRequested = true
		op.view.Cause, op.view.ObservedAt = "cancel_requested", now()
		op.cancel()
	}
	m.mu.Unlock()
	if process != nil {
		terminateOwned(process)
	}
	m.log.Info("onboarding local model operation cancellation requested", "operation_id", operationID, "receipt", true)
	if setup {
		return m.ReadSetup(ctx, operationID)
	}
	targetRevision, targetEndpoint, _, targetErr := m.target(ctx, bindingID)
	if targetErr != nil {
		return m.targetUnavailable(operationID), nil
	}
	return m.readInventory(ctx, operationID, localTarget{bindingID: bindingID, revision: targetRevision, endpoint: targetEndpoint})
}

func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	processes := make([]seam.JobProcess, 0, len(m.ops))
	for _, op := range m.ops {
		if op.view.Status == "queued" || op.view.Status == "running" {
			op.cancelRequested = true
			op.cancel()
			if op.process != nil {
				processes = append(processes, op.process)
			}
		}
	}
	for process := range m.ownedProcesses {
		processes = append(processes, process)
	}
	m.mu.Unlock()
	m.stop()
	for _, process := range processes {
		terminateOwned(process)
	}
	m.wg.Wait()
}

func (m *Manager) run(op *operation) {
	defer m.wg.Done()
	defer close(op.done)
	defer op.cancel()
	m.setStatus(op, "running", "")
	if _, err := m.tags(op.ctx, op.endpoint); err != nil {
		m.interruptedOrFailed(op, err)
		return
	}
	if err := m.pull(op); err != nil {
		if op.ctx.Err() != nil {
			m.interrupted(op)
		} else {
			m.fail(op, cause(err))
		}
		return
	}
	models, err := m.tags(op.ctx, op.endpoint)
	if err != nil {
		m.interruptedOrFailed(op, err)
		return
	}
	for _, model := range models {
		if matchesPulledModel(op, model.ID) && model.Digest != "" && model.RemoteModel == "" && model.RemoteHost == "" {
			m.mu.Lock()
			completed := op.view.Status != "cancelled" && !op.cancelRequested
			if completed {
				op.view.Status, op.view.Digest, op.view.ObservedAt = "succeeded", model.Digest, now()
			} else if op.view.Status != "cancelled" {
				op.view.Status, op.view.Cause, op.view.ObservedAt = "cancelled", "cancel_requested", now()
			}
			m.mu.Unlock()
			if completed {
				m.log.Info("onboarding local model pull completed", "operation_id", op.id, "model", op.model, "digest", model.Digest, "receipt", true)
			}
			return
		}
	}
	if op.ctx.Err() != nil {
		m.interrupted(op)
		return
	}
	m.fail(op, "model_not_local")
}

func (m *Manager) config(ctx context.Context) (uint64, string, error) {
	if m.readConfig == nil {
		return 0, "", &Error{Cause: "configuration_unavailable", Message: "Local model configuration is unavailable."}
	}
	revision, endpoint, err := m.readConfig(ctx)
	if err != nil {
		return 0, "", err
	}
	if revision == 0 || endpoint == "" {
		return 0, "", &Error{Cause: "configuration_unavailable", Message: "Local model configuration is unavailable."}
	}
	if _, err := endpointURL(endpoint, "/api/tags"); err != nil {
		return 0, "", &Error{Cause: "invalid_endpoint", Message: "The configured local model endpoint is invalid."}
	}
	return revision, endpoint, nil
}
