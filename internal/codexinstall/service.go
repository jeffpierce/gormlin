package codexinstall

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type Options struct {
	Launcher  seam.JobProcessLauncher
	Discovery seam.CredentialDiscovery
	Logger    *slog.Logger
}

type planner func(seam.OpaqueID) (seam.JobProcessSpec, string, error)

var errUnsupportedOS = errors.New("unsupported operating system")

type Service struct {
	mu        sync.Mutex
	ctx       context.Context
	cancel    context.CancelFunc
	launcher  seam.JobProcessLauncher
	discovery seam.CredentialDiscovery
	log       *slog.Logger
	plan      planner
	current   *operation
	last      seam.CodexInstallObservation
	closed    bool
	sink      stateSinkRef
}

type operation struct {
	mu                sync.Mutex
	commandID         seam.OpaqueID
	observation       seam.CodexInstallObservation
	process           seam.JobProcess
	started           time.Time
	cancelRequested   bool
	shutdown          bool
	startCause        seam.CodexInstallCause
	terminationErr    string
	tempFile          string
	cleanupPending    bool
	cleanupIntent     bool
	cleanupRootExited bool
	cleanupGroupEmpty bool
	starting          bool
	ctx               context.Context
	cancel            context.CancelFunc
	done              chan struct{}
}

func New(options Options) *Service {
	if options.Logger == nil {
		options.Logger = slog.Default()
	}
	if options.Launcher == nil {
		options.Launcher = jobprocess.NewWithLogger(options.Logger)
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{ctx: ctx, cancel: cancel, launcher: options.Launcher, discovery: options.Discovery,
		log: options.Logger, plan: defaultPlan}
}

func (s *Service) Install(ctx context.Context) (seam.CodexInstallObservation, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return seam.CodexInstallObservation{}, installError(seam.CodexInstallCauseCancelled, err)
	}
	cleanupRetried := false
	for {
		s.mu.Lock()
		pending := s.current
		if pending != nil && pending.cleanupPending && !cleanupRetried {
			s.mu.Unlock()
			s.retryCleanup(pending, true)
			cleanupRetried = true
			continue
		}
		if pending != nil && pending.cleanupPending {
			out := cloneObservation(pending.observation)
			s.mu.Unlock()
			return out, nil
		}
		if s.closed {
			s.mu.Unlock()
			return seam.CodexInstallObservation{}, installError(seam.CodexInstallCauseHostClosed, nil)
		}
		if active := s.activeLocked(); active != nil {
			s.mu.Unlock()
			return cloneObservation(*active), nil
		}
		id := seam.NewOpaqueID()
		opCtx, cancel := context.WithCancel(s.ctx)
		op := &operation{commandID: id, ctx: opCtx, cancel: cancel, done: make(chan struct{})}
		op.observation = seam.CodexInstallObservation{SchemaVersion: seam.CodexInstallSchema,
			CommandID: id, State: seam.CodexInstallStarting, ObservedAt: nowText()}
		s.current = op
		s.last = cloneObservation(op.observation)
		s.changed()
		s.mu.Unlock()
		go s.prepareAndLaunch(op)
		return s.snapshot(op), nil
	}
}

func (s *Service) Read(ctx context.Context) (seam.CodexInstallObservation, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return seam.CodexInstallObservation{}, installError(seam.CodexInstallCauseCancelled, err)
	}
	s.mu.Lock()
	if s.current != nil {
		out := cloneObservation(s.current.observation)
		s.mu.Unlock()
		return out, nil
	}
	if s.last.CommandID != "" {
		out := cloneObservation(s.last)
		s.mu.Unlock()
		return out, nil
	}
	s.mu.Unlock()
	readCtx, stop := s.readContext(ctx)
	defer stop()
	discovery := s.discover(readCtx)
	if err := readCtx.Err(); err != nil {
		return seam.CodexInstallObservation{}, installError(seam.CodexInstallCauseCancelled, err)
	}
	out := seam.CodexInstallObservation{SchemaVersion: seam.CodexInstallSchema,
		State: seam.CodexInstallIdle, ObservedAt: nowText()}
	applyDiscovery(&out, discovery)
	return out, nil
}

func (s *Service) Cancel(ctx context.Context, id seam.OpaqueID) (seam.CodexInstallObservation, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return seam.CodexInstallObservation{}, installError(seam.CodexInstallCauseCancelled, err)
	}
	if id == "" {
		return seam.CodexInstallObservation{}, installError(seam.CodexInstallCauseMissingCommandID, nil)
	}
	s.mu.Lock()
	op := s.current
	if op == nil || op.commandID != id {
		s.mu.Unlock()
		return seam.CodexInstallObservation{}, installError(seam.CodexInstallCauseUnknownOperation, nil)
	}
	if terminal(op.observation.State) && !op.cleanupPending {
		out := cloneObservation(op.observation)
		s.mu.Unlock()
		return out, nil
	}
	if terminal(op.observation.State) && op.cleanupPending {
		s.mu.Unlock()
		cleanupErr := s.retryCleanup(op, true)
		return s.snapshot(op), cleanupErr
	}
	op.cancelRequested = true
	op.cleanupIntent = true
	if op.cancel != nil {
		op.cancel()
	}
	op.observation.State = seam.CodexInstallCancelling
	op.observation.ObservedAt = nowText()
	s.last = cloneObservation(op.observation)
	s.changed()
	proc := op.process
	if proc == nil {
		out := cloneObservation(op.observation)
		s.mu.Unlock()
		return out, nil
	}
	s.mu.Unlock()
	terminateCtx, terminateCancel := context.WithTimeout(context.Background(), installCleanupWait)
	err := proc.Terminate(terminateCtx)
	terminateCancel()
	if err != nil {
		s.mu.Lock()
		if op.observation.TerminationError == "" {
			op.terminationErr = safeProcessError(err)
			op.observation.TerminationError = op.terminationErr
			op.observation.CauseType = seam.CodexInstallCauseTerminationFailed
			op.observation.ObservedAt = nowText()
			s.last = cloneObservation(op.observation)
			s.changed()
		}
		out := cloneObservation(op.observation)
		s.mu.Unlock()
		return out, nil
	}
	s.mu.Lock()
	out := cloneObservation(op.observation)
	s.mu.Unlock()
	return out, nil
}

func (s *Service) Close() error {
	s.mu.Lock()
	s.closed = true
	s.cancel()
	op := s.current
	if op == nil {
		s.mu.Unlock()
		return nil
	}
	if !terminal(op.observation.State) {
		op.shutdown, op.cancelRequested = true, true
		op.cleanupIntent = true
		if op.cancel != nil {
			op.cancel()
		}
		op.observation.State = seam.CodexInstallCancelling
		op.observation.CauseType = seam.CodexInstallCauseShutdown
		op.observation.ObservedAt = nowText()
		s.last = cloneObservation(op.observation)
		s.changed()
	}
	s.mu.Unlock()
	s.retryCleanup(op, true)
	select {
	case <-op.done:
	case <-time.After(3 * time.Second):
		return errors.New("codex installer operation did not settle before shutdown timeout")
	}
	s.mu.Lock()
	pending := op.cleanupPending
	errText := op.terminationErr
	s.mu.Unlock()
	if pending {
		if errText == "" {
			return errors.New("codex installer cleanup remains unconfirmed")
		}
		return errors.New("codex installer cleanup remains unconfirmed: " + errText)
	}
	return nil
}

func (s *Service) readContext(parent context.Context) (context.Context, func()) {
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(s.ctx)
	stop := context.AfterFunc(parent, cancel)
	return ctx, func() { stop(); cancel() }
}

func (s *Service) activeLocked() *seam.CodexInstallObservation {
	if s.current == nil || (terminal(s.current.observation.State) && !s.current.cleanupPending) {
		return nil
	}
	out := cloneObservation(s.current.observation)
	return &out
}

func terminal(state seam.CodexInstallState) bool {
	switch state {
	case seam.CodexInstallDone, seam.CodexInstallFailed, seam.CodexInstallCancelled,
		seam.CodexInstallAlreadyPresent:
		return true
	default:
		return false
	}
}
