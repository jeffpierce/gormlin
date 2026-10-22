package appserver

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
)

// Ported from gormlin-app/internal/provider/codex/appserver/thread.go:49-291.
// Manager owns the caller-key -> Codex thread mapping. A persisted id is
// committed only after a clean turn; only the known "no rollout" resume error
// starts a replacement thread, while other failures remain visible.

// Store is the durable conversation-key to provider-thread mapping.
type Store interface {
	Load(key string) (threadID string, ok bool)
	Save(key, threadID string) error
	Delete(key string) error
}

type Manager struct {
	conn  *Conn
	store Store
	mu    sync.Mutex
	live  map[string]string
}

func NewManager(c *Conn, s Store) *Manager {
	return &Manager{conn: c, store: s, live: map[string]string{}}
}

type Outcome int

const (
	OutcomeStarted Outcome = iota
	OutcomeResumed
	OutcomeCached
	OutcomeRestarted
)

func (o Outcome) String() string {
	switch o {
	case OutcomeResumed:
		return "resumed"
	case OutcomeCached:
		return "cached"
	case OutcomeRestarted:
		return "restarted"
	default:
		return "started"
	}
}

// Thread returns a live thread for key, starting or resuming it as needed. It
// does not persist the id; callers call Commit after a clean turn.
func (m *Manager) Thread(ctx context.Context, key string, start ThreadStartParams) (string, Outcome, error) {
	if key == "" {
		id, err := m.start(ctx, start)
		return id, OutcomeStarted, err
	}
	m.mu.Lock()
	if id, ok := m.live[key]; ok {
		m.mu.Unlock()
		return id, OutcomeCached, nil
	}
	m.mu.Unlock()
	if m.store != nil {
		if prev, ok := m.store.Load(key); ok && prev != "" {
			id, outcome, err := m.resumeOrRestart(ctx, key, prev, start)
			if err != nil {
				return "", OutcomeStarted, err
			}
			m.remember(key, id)
			return id, outcome, nil
		}
	}
	id, err := m.start(ctx, start)
	if err != nil {
		return "", OutcomeStarted, err
	}
	m.remember(key, id)
	return id, OutcomeStarted, nil
}

func (m *Manager) resumeOrRestart(ctx context.Context, key, prev string, start ThreadStartParams) (string, Outcome, error) {
	var out ThreadResult
	err := m.conn.Do(ctx, MethodThreadResume, ThreadResumeParams{
		ThreadID:              prev,
		BaseInstructions:      start.BaseInstructions,
		DeveloperInstructions: start.DeveloperInstructions,
		Model:                 start.Model,
		Cwd:                   start.Cwd,
		ApprovalPolicy:        start.ApprovalPolicy,
		Sandbox:               start.Sandbox,
		Config:                start.Config,
	}, &out)
	switch {
	case err == nil:
		if out.Thread.ID == "" {
			return "", OutcomeStarted, errors.New("appserver: thread/resume returned an empty thread id")
		}
		return out.Thread.ID, OutcomeResumed, nil
	case isNotResumable(err):
		slog.Info("codex app-server: persisted thread cannot be resumed; starting fresh",
			"key", key, "thread", prev, "reason", err)
		if m.store != nil {
			if derr := m.store.Delete(key); derr != nil {
				slog.Warn("codex app-server: could not clear dead thread id", "key", key, "err", derr)
			}
		}
		id, serr := m.start(ctx, start)
		if serr != nil {
			return "", OutcomeStarted, serr
		}
		return id, OutcomeRestarted, nil
	default:
		return "", OutcomeStarted, err
	}
}

func (m *Manager) start(ctx context.Context, p ThreadStartParams) (string, error) {
	var out ThreadResult
	if err := m.conn.Do(ctx, MethodThreadStart, p, &out); err != nil {
		return "", err
	}
	if out.Thread.ID == "" {
		return "", errors.New("appserver: thread/start returned an empty thread id")
	}
	return out.Thread.ID, nil
}

func (m *Manager) remember(key, id string) {
	m.mu.Lock()
	m.live[key] = id
	m.mu.Unlock()
}

// Commit records key -> threadID after a clean turn. Store failures degrade to
// process-local continuity and are logged rather than turning a completed turn
// into a failed turn.
func (m *Manager) Commit(key, threadID string) {
	if key == "" || threadID == "" || m.store == nil {
		return
	}
	if err := m.store.Save(key, threadID); err != nil {
		slog.Warn("codex app-server: could not persist thread id", "key", key, "thread", threadID, "err", err)
	}
}

// Forget removes a key from both the in-process cache and durable store.
func (m *Manager) Forget(key string) {
	if key == "" {
		return
	}
	m.mu.Lock()
	delete(m.live, key)
	m.mu.Unlock()
	if m.store != nil {
		if err := m.store.Delete(key); err != nil {
			slog.Warn("codex app-server: could not clear thread id", "key", key, "err", err)
		}
	}
}

func isNotResumable(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "no rollout")
}
