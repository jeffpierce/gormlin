package onboardinglocal

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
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
	stateScope                                                            *stateScopeLease
	stateAdmissionActive                                                  bool
	stateUsers, setupCancelPending                                        int
	cleanupProducers, launchProducers                                     int
	setupAggregateFence                                                   *setupAggregateFence
	pullWorkerFinished                                                    bool
	pullCancelRefs                                                        int
	pullScopeReleased                                                     bool
	settledProcesses                                                      map[seam.JobProcess]seam.JobProcessExit
	setupResources                                                        []setupResource
	setupResourceRevision, setupResourcePersisted, setupAggregateRevision uint64
	setupAggregateDirty                                                   bool
	processResources                                                      map[seam.JobProcess]string
	principalID                                                           seam.OpaqueID
	setupJobID                                                            string
	setupLease                                                            *setupOwnerLease
	effectPhase                                                           string
	effectState                                                           string
	effectAdmitted                                                        bool
	setupPersistError                                                     bool
	setupStatusPreparations                                               int
	setupWorkerPanicked, setupReconciling                                 bool
	setupStatusAttempt                                                    *setupStatusAttempt
	setupStatusSettled                                                    chan struct{}
	setupReconciledView                                                   *seam.LocalModelOperation
	setupAdmissionEnvelope                                                *jobfiles.Job
	setupAdmissionPin                                                     *setupPinnedAttempt
	setupAdmissionRelease                                                 *jobfiles.FinalizationRelease
	cleanupPreviousCause                                                  string
	id, model, endpoint, pullModel                                        string
	kind, stage                                                           string
	bindingID                                                             string
	consent                                                               seam.LocalModelSetupConsent
	revision                                                              uint64
	ctx                                                                   context.Context
	cancel                                                                context.CancelFunc
	seq                                                                   uint64
	cancelRequested, readsDone                                            bool
	pageReads                                                             setupPageReads // setup.go setupSnapshot
	lastProgress                                                          time.Time
	view                                                                  seam.LocalModelOperation
	process                                                               seam.JobProcess
	done                                                                  chan struct{}
}

type Manager struct {
	ctx                        context.Context
	stop                       context.CancelFunc
	readConfig                 seam.LocalModelConfig
	readEmbeddingConfig        seam.LocalModelEmbeddingConfig
	targetReader               seam.LocalModelTargetReader
	installer                  platformInstaller
	processLauncher            seam.JobProcessLauncher
	log                        *slog.Logger
	client                     *http.Client
	downloadClient             *http.Client
	mu                         sync.Mutex
	setupMu                    sync.Mutex
	setupJobs                  *jobfiles.Store
	setupGood                  setupLastGood
	setupAdmission             bool
	setupStartWorker           bool
	setupReadWorker            bool
	setupListWorker            bool
	setupCancelWorker          bool
	setupRetryWorker           *setupRetryInvocation
	setupAcknowledgeWorker     bool
	setupProcessRecoveryWorker bool
	setupCleanupCheck          *ownedCleanupCheck
	setupAdmissionJob          string
	setupPinRelease            *setupPinRelease
	setupReleaseWatcher        *setupReleaseWatcher
	setupReleaseReconciling    int
	setupAuxHandoffs           map[*jobfiles.FinalizationRelease]struct{}
	setupLifecycleReady        bool
	setupRecoveries            map[string]bool
	setupColdAttempts          map[string]*setupColdAttempt
	setupRecoverProcess        func(context.Context, seam.HostProcessIdentity) (seam.OrphanOutcome, error)
	seq                        uint64
	ops                        map[string]*operation
	ownedProcesses             map[seam.JobProcess]struct{}
	pendingProcesses           map[seam.JobProcess]struct{}
	cleanupAttempts            map[seam.JobProcess]*ownedCleanupAttempt
	launches                   map[*ownedLaunch]struct{}
	processOperations          map[seam.JobProcess]*operation
	retainedPaths              map[string]*operation
	pathCleanup                map[string]func() error
	pathAttempts               map[string]*retainedPathAttempt
	retainedPathLocks          map[string]*retainedPathLocker
	setupStageHandles          map[string]setupStageHandle
	closed                     bool
	wg                         sync.WaitGroup
	wgDone                     chan struct{}
	wgWaitStarted              bool
	stateDeliveryOnce          sync.Once
	stateDelivery              *stateNotifier
	stateProducersFinished     bool
	setupProjectionEpoch       atomic.Uint64
	setupProjectionOnce        sync.Once
	setupProjectionID          string
}

func New(parent context.Context, readConfig seam.LocalModelConfig, log *slog.Logger) *Manager {
	return newManager(parent, readConfig, log, nil, nil)
}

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
	setupOperation := operation != nil && operation.kind == "embedding_setup"
	wrongTarget := operation != nil && operation.bindingID != bindingID
	m.mu.Unlock()
	if setupOperation {
		return seam.LocalModelSnapshot{}, &Error{Cause: "operation_not_found", Message: "The local model operation is unavailable."}
	}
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

func (m *Manager) StartPull(ctx context.Context, commandID string, model, bindingID string) (seam.LocalModelSnapshot, error) {
	if invalidToken(commandID, 128) || invalidToken(model, 256) || (bindingID != "" && invalidToken(bindingID, 256)) {
		return seam.LocalModelSnapshot{}, &Error{Cause: "invalid_request", Message: "Pull requires a bounded command id and model."}
	}
	pullModel := canonicalModel(model)
	if bindingID != "" {
		pullModel = model
	}
	if replay, err, ok := m.replay(ctx, commandID, model, bindingID); ok {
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
	scope, err := m.ensureStateDelivery().TryReserve(commandID)
	if err != nil {
		return seam.LocalModelSnapshot{}, stateDeliveryAdmissionError()
	}
	retainScope := false
	defer func() {
		if !retainScope {
			scope.Release()
		}
	}()
	m.mu.Lock()
	if existing := m.ops[commandID]; existing != nil {
		matches := samePullRequest(existing, model, bindingID)
		m.mu.Unlock()
		if !matches {
			return seam.LocalModelSnapshot{}, pullCommandConflict()
		}
		return m.Read(ctx, commandID, bindingID)
	}
	if m.closed {
		m.mu.Unlock()
		return seam.LocalModelSnapshot{}, &Error{Cause: "host_shutting_down", Message: "The local model host is shutting down."}
	}
	opCtx, cancel := context.WithCancel(m.ctx)
	m.seq++
	op := &operation{stateScope: scope, id: commandID, model: model, pullModel: pullModel, endpoint: endpoint, revision: revision, kind: "pull", stage: "pull", bindingID: bindingID, ctx: opCtx, cancel: cancel, seq: m.seq, done: make(chan struct{}),
		view: seam.LocalModelOperation{OperationID: commandID, Kind: "pull", Stage: "pull", ModelBindingID: bindingID, Model: model, Status: "queued", Endpoint: endpoint, ConfigRevision: revision, ObservedAt: now()}}
	m.ops[commandID] = op
	retainScope = true
	m.wg.Add(1)
	m.mu.Unlock()
	m.log.Info("onboarding local model pull accepted", "operation_id", commandID, "model", model, "endpoint", endpoint, "config_revision", revision, "receipt", true)
	go m.run(op)
	return m.snapshot(revision, endpoint, op), nil
}

func (m *Manager) run(op *operation) {
	defer m.wg.Done()
	defer close(op.done)
	defer op.cancel()
	defer m.finishPullWorker(op)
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
			changed := false
			if completed {
				op.view.Status, op.view.Digest, op.view.ObservedAt = "succeeded", model.Digest, now()
				changed = true
			} else if op.view.Status != "cancelled" {
				cause := "cancel_requested"
				if op.view.Cause == "process_cleanup_unconfirmed" {
					cause = op.view.Cause
				}
				op.view.Status, op.view.Cause, op.view.ObservedAt = "cancelled", cause, now()
				changed = true
			}
			if changed {
				m.bumpSetupProjection()
			}
			m.mu.Unlock()
			if changed {
				m.changedOperation(op)
			}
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
