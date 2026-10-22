package providerhost

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// shutdownProgress records which provider owner Close is working on, so a
// caller waiting on a slow quit can name the step instead of reporting
// silence. It records names, durations and error types only.
type shutdownProgress struct {
	mu        sync.Mutex
	started   time.Time
	current   string
	stepStart time.Time
	done      []string
}

// shutdownStep runs one owner's close as a named, timed step.
func (r *Resources) shutdownStep(name string, fn func() error) error {
	p := &r.progress
	p.mu.Lock()
	now := time.Now()
	if p.started.IsZero() {
		p.started = now
	}
	p.current, p.stepStart = name, now
	p.mu.Unlock()
	err := fn()
	p.mu.Lock()
	entry := fmt.Sprintf("%s=%dms", name, time.Since(p.stepStart).Milliseconds())
	if err != nil {
		entry += fmt.Sprintf("(%T)", err)
	}
	p.done = append(p.done, entry)
	p.current = ""
	p.mu.Unlock()
	return err
}

// ShutdownProgress returns slog attributes describing Close's progress: the
// step in flight and how long it has run, plus each finished step's duration.
// It is safe on a nil Resources and before Close starts.
func (r *Resources) ShutdownProgress() []any {
	if r == nil {
		return []any{"provider_shutdown", "no_resources"}
	}
	p := &r.progress
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.started.IsZero() {
		return []any{"provider_shutdown", "not_started"}
	}
	attrs := []any{"provider_shutdown_elapsed_ms", time.Since(p.started).Milliseconds(),
		"provider_steps_done", strings.Join(p.done, ",")}
	if p.current != "" {
		attrs = append(attrs, "provider_step", p.current,
			"provider_step_elapsed_ms", time.Since(p.stepStart).Milliseconds())
	}
	return attrs
}
