package heartbeatruntime

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// schedulerGap is the least time between two passes that changes started:
// while a heartbeat's wake runs, its conversation reports work with every
// line, and the scheduler reads the result at most once per gap.
var schedulerGap = time.Second

type Service struct {
	Config
	cancel    context.CancelFunc
	done      chan struct{}
	once      sync.Once
	notes     diag.Transition
	ownership chan struct{}
	// failed is set by a pass step that must be retried (retryLater).
	failed atomic.Bool
	// awaiting is whether a last occurrence waits on its wake's result.
	awaiting atomic.Bool
	retry    statewatch.Backoff
	// claimPass is the claim pass; tests replace it.
	claimPass func(time.Time)
	// admitWake is Conversations.AdmitInboxWake; tests make it fail.
	admitWake func(context.Context, *conversation.WorkProducer, seam.WakeCreateCommand) (seam.WakeAdmission, error)
	names     agentNames
}

func New(ctx context.Context, cfg Config) (*Service, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if cfg.Lifetime == nil {
		cfg.Lifetime = ctx
	}
	if cfg.Homes == nil || cfg.Store == nil || cfg.Conversations == nil || cfg.Configuration == nil || cfg.Endpoint.PrincipalID == "" {
		return nil, errors.New("heartbeat: runtime dependencies are incomplete")
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	lifetime, cancel := context.WithCancel(cfg.Lifetime)
	cfg.Lifetime = lifetime
	s := &Service{Config: cfg, cancel: cancel, done: make(chan struct{}), ownership: make(chan struct{}, 1)}
	s.claimPass, s.admitWake = s.claimDue, cfg.Conversations.AdmitInboxWake
	go s.loop()
	go s.triggerLoop()
	return s, nil
}

func (s *Service) Close() error {
	if s == nil {
		return nil
	}
	s.once.Do(func() { s.cancel() })
	<-s.done
	return nil
}

// loop claims what is due once at start, then only when a schedule changes,
// when the earliest next due time arrives, when an enrolled wake's
// conversation reports work, or when a failed step is retried.
func (s *Service) loop() {
	defer close(s.done)
	wake := s.Store.Subscribe()
	defer wake.Close()
	if s.WorkChanges != nil {
		go s.forwardWork(wake)
	}
	s.retry = statewatch.Backoff{First: time.Second, Max: time.Minute}
	s.Logger.Info("heartbeat.scheduler_started", "module", "heartbeat", "receipt", true,
		"wakes_on", "the earliest schedule due time, a schedule change, a running wake's result, a failed step's retry")
	statewatch.Loop{Wake: wake.C(), Gap: schedulerGap, Pass: s.pass}.Run(s.Lifetime)
}

// forwardWork wakes the scheduler on conversation work only while a last
// occurrence waits on its wake's result; otherwise work is not its concern.
func (s *Service) forwardWork(wake *statewatch.Signal) {
	for {
		select {
		case <-s.Lifetime.Done():
			return
		case <-s.WorkChanges:
			if s.awaiting.Load() {
				wake.Raise()
			}
		}
	}
}

// pass claims and reconciles, then returns the next moment it must run with
// nothing changing: the earliest due time, or a retry when a step failed or a
// schedule is still due.
func (s *Service) pass(now time.Time) time.Time {
	s.failed.Store(false)
	s.claimPass(now.UTC())
	ctx, cancel := context.WithTimeout(s.Lifetime, 800*time.Millisecond)
	due, awaiting, err := s.Store.NextWake(ctx, s.Endpoint.PrincipalID)
	cancel()
	s.awaiting.Store(awaiting)
	if err != nil {
		s.notes.Fail(s.Logger, slog.LevelWarn, "next_wake", err.Error(), "heartbeat.next_wake_failed", "module", "heartbeat", "effect", "the next due time is unknown; read again after a retry", "cause", err.Error())
		s.failed.Store(true)
	} else {
		s.notes.Recover(s.Logger, "next_wake", "heartbeat.next_wake_recovered", "module", "heartbeat")
	}
	if !s.failed.Load() && (due.IsZero() || due.After(time.Now())) {
		s.retry.Reset()
		s.Logger.Debug("heartbeat.scheduler_armed", "module", "heartbeat", "next_due_at", due, "awaiting_result", awaiting)
		return due
	}
	retryAt := time.Now().Add(s.retry.Next())
	if !due.IsZero() && due.After(time.Now()) && due.Before(retryAt) {
		retryAt = due
	}
	s.Logger.Debug("heartbeat.scheduler_retry", "module", "heartbeat", "retry_at", retryAt, "step_failed", s.failed.Load(), "awaiting_result", awaiting)
	return retryAt
}

// retryLater marks this pass for a timed retry: a step failed in a way the
// next change might not reveal.
func (s *Service) retryLater() { s.failed.Store(true) }

func (s *Service) claimDue(now time.Time) {
	if err := s.Store.RetryPendingSave(s.Lifetime); err != nil {
		s.retryLater()
		s.notes.Fail(s.Logger, slog.LevelWarn, "settings_join", err.Error(), "heartbeat.settings_join_pending", "cause", err.Error(), "effect", "live ownership retained; settings save retried")
	} else {
		s.notes.Recover(s.Logger, "settings_join", "heartbeat.settings_join_recovered")
	}
	cursor := ""
	for page := 0; page < 2; page++ {
		ctx, cancel := context.WithTimeout(s.Lifetime, 800*time.Millisecond)
		items, err := s.Store.List(ctx, s.Endpoint.PrincipalID, cursor, 100)
		cancel()
		if err != nil {
			s.retryLater()
			s.notes.Fail(s.Logger, slog.LevelWarn, "scan", err.Error(), "heartbeat.scan_failed", "module", "heartbeat", "effect", "no schedule is checked until the scan recovers", "cause", err.Error())
			return
		}
		s.notes.Recover(s.Logger, "scan", "heartbeat.scan_recovered", "module", "heartbeat")
		for _, schedule := range items.Schedules {
			s.claimSchedule(schedule, now)
		}
		if !items.HasMore {
			return
		}
		cursor = items.NextCursor
	}
}
