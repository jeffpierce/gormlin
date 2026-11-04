package heartbeatruntime

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

type Service struct {
	Config
	cancel context.CancelFunc
	done   chan struct{}
	once   sync.Once
	notes  failureNotes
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
	s := &Service{Config: cfg, cancel: cancel, done: make(chan struct{})}
	go s.loop()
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

func (s *Service) loop() {
	defer close(s.done)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.Lifetime.Done():
			return
		case now := <-ticker.C:
			s.tick(now.UTC())
		}
	}
}

func (s *Service) tick(now time.Time) {
	cursor := ""
	for page := 0; page < 2; page++ {
		ctx, cancel := context.WithTimeout(s.Lifetime, 800*time.Millisecond)
		items, err := s.Store.List(ctx, s.Endpoint.PrincipalID, cursor, 100)
		cancel()
		if err != nil {
			s.notes.note(s.Logger, "scan", "heartbeat.scan_failed", err.Error(), "module", "heartbeat", "effect", "no schedule is checked until the scan recovers")
			return
		}
		s.notes.recovered(s.Logger, "scan", "heartbeat.scan_recovered", "module", "heartbeat")
		for _, schedule := range items.Schedules {
			s.tickSchedule(schedule, now)
		}
		if !items.HasMore {
			return
		}
		cursor = items.NextCursor
	}
}
