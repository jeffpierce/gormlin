package library

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/layoutfile"
)

func (p *tabPersister) queueSession(revision SessionRevision, layout layoutfile.Layout) {
	p.mu.Lock()
	p.latestRevision = revision
	p.pending = &queuedSessionLayout{revision: revision, layout: cloneSessionLayout(layout)}
	p.signalChangedLocked()
	p.mu.Unlock()
	p.signalWake()
}

func (p *tabPersister) writeLoop() {
	for range p.wake {
		p.writeWhenReady()
	}
}

func (p *tabPersister) writeWhenReady() {
	for {
		p.mu.Lock()
		if !p.enabled || p.pending == nil || p.inFlight != 0 {
			p.mu.Unlock()
			return
		}
		forced := p.force
		if forced {
			p.force = false
		}
		wait := time.Duration(0)
		if !forced && !p.lastAttemptAt.IsZero() {
			wait = time.Until(p.lastAttemptAt.Add(layoutWriteInterval))
		}
		if wait > 0 {
			p.mu.Unlock()
			timer := time.NewTimer(wait)
			select {
			case <-timer.C:
			case <-p.wake:
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
			}
			continue
		}
		item := *p.pending
		item.layout = cloneSessionLayout(item.layout)
		p.inFlight = item.revision
		p.lastAttemptAt = time.Now()
		p.signalChangedLocked()
		p.mu.Unlock()

		err := p.writeLayout(item)

		p.mu.Lock()
		p.inFlight = 0
		p.attempts++
		p.lastAttemptRev, p.lastAttemptErr = item.revision, err
		if err != nil {
			p.lastErr, p.lastErrorRev = err, item.revision
		} else {
			if item.revision > p.persistedRevision {
				p.persistedRevision = item.revision
			}
			if p.pending != nil && p.pending.revision == item.revision {
				p.pending = nil
			}
			if p.lastErr != nil && p.lastErrorRev <= item.revision {
				p.lastErr, p.lastErrorRev = nil, 0
			}
		}
		p.signalChangedLocked()
		p.mu.Unlock()
		return
	}
}

func (p *tabPersister) writeLayout(item queuedSessionLayout) error {
	l := cloneSessionLayout(item.layout)
	err := p.file.Update(func(cur *layoutfile.Layout) {
		cur.Tabs, cur.ActiveTabID = l.Tabs, l.ActiveTabID
		cur.ClosedTabs, cur.Answers, cur.ClosedAnswers = l.ClosedTabs, l.Answers, l.ClosedAnswers
	})
	if err != nil {
		wrapped := fmt.Errorf("save browser session revision %d: %w", item.revision, err)
		slog.Default().Error("browser tabs layout save failed", "module", "browser", "effect", "tab_layout_not_persisted_across_restart",
			"revision", item.revision, "tabs", len(l.Tabs), "cause", wrapped)
		return wrapped
	}
	slog.Default().Debug("browser tabs layout saved", "module", "browser", "revision", item.revision,
		"tabs", len(l.Tabs), "active", l.ActiveTabID, "closed_tabs", len(l.ClosedTabs),
		"answers", len(l.Answers), "closed_answers", len(l.ClosedAnswers))
	return nil
}

// RetrySessionSave schedules one rate-limited attempt for the current pending
// snapshot. An in-flight write of that same revision is joined, not duplicated.
func (s *Store) RetrySessionSave() error {
	p, err := s.sessionPersister()
	if p == nil {
		p, err = s.retryTabPersister()
	}
	if err != nil {
		return err
	}
	p.mu.Lock()
	if !p.enabled {
		p.mu.Unlock()
		return fmt.Errorf("browser session persistence has not been enabled")
	}
	if p.pending == nil || p.inFlight == p.pending.revision {
		p.mu.Unlock()
		return nil
	}
	p.mu.Unlock()
	p.signalWake()
	return nil
}

// FlushSession requests an immediate attempt or joins the current writer and
// waits for the requested revision to become durable, fail, or be canceled.
func (s *Store) FlushSession(ctx context.Context, min SessionRevision) (SessionSaveObservation, error) {
	if ctx == nil {
		return unavailableSessionSave(0, fmt.Errorf("browser session flush requires a context")), fmt.Errorf("browser session flush requires a context")
	}
	p, openErr := s.sessionPersister()
	if p == nil {
		o, _ := s.ObserveSessionSave()
		if o.Error == nil {
			o.Error = openErr
		}
		return o, o.Error
	}
	p.mu.Lock()
	if min == 0 && p.latestRevision > p.persistedRevision {
		min = p.latestRevision
	}
	startAttempts := p.attempts
	wakeWriter := false
	if p.persistedRevision >= min {
		o := p.observationLocked()
		p.mu.Unlock()
		return o, nil
	}
	if p.pending != nil {
		if !p.enabled {
			o := p.observationLocked()
			p.mu.Unlock()
			return o, fmt.Errorf("browser session persistence has not been enabled")
		}
		if p.inFlight != p.pending.revision {
			p.force = true
			wakeWriter = true
		}
	}
	p.mu.Unlock()
	if wakeWriter {
		p.signalWake()
	}

	for {
		p.mu.Lock()
		o := p.observationLocked()
		changed := p.changed
		if o.PersistedRevision >= min {
			p.mu.Unlock()
			return o, nil
		}
		if p.attempts > startAttempts && p.lastAttemptRev >= min && p.lastAttemptErr != nil {
			err := p.lastAttemptErr
			p.mu.Unlock()
			return o, err
		}
		if p.pending != nil && !p.enabled {
			p.mu.Unlock()
			return o, fmt.Errorf("browser session persistence has not been enabled")
		}
		if err := ctx.Err(); err != nil {
			p.mu.Unlock()
			return o, err
		}
		p.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-changed:
		}
	}
}

// FlushTabs is the legacy shutdown wrapper. A nil return means the latest
// snapshot observed at entry is durable, not merely queued.
func (s *Store) FlushTabs() error {
	if s == nil {
		return fmt.Errorf("browser session persistence unavailable")
	}
	o, _ := s.ObserveSessionSave()
	_, err := s.FlushSession(context.Background(), o.LatestRevision)
	return err
}
