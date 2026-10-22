//go:build windows || darwin || linux

package shell

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

const windowLayoutVersion = 1

type windowLayoutState struct {
	Version   int   `json:"version"`
	X         int32 `json:"x"`
	Y         int32 `json:"y"`
	Width     int32 `json:"width"`
	Height    int32 `json:"height"`
	Maximized bool  `json:"maximized"`
}

type windowLayoutWriter struct {
	mu    sync.Mutex
	path  string
	state windowLayoutState
}

func restoreWindowLayout(path string, fallback Bounds) (windowLayoutState, bool, error) {
	state := windowLayoutState{Version: windowLayoutVersion, X: fallback.X, Y: fallback.Y,
		Width: fallback.Width, Height: fallback.Height}
	if path == "" {
		return state, false, nil
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return state, false, nil
	}
	if err != nil {
		return state, false, err
	}
	var saved windowLayoutState
	if err := json.Unmarshal(raw, &saved); err != nil {
		return state, false, fmt.Errorf("decode saved window layout: %w", err)
	}
	if saved.Version != windowLayoutVersion || saved.Width < 320 || saved.Height < 240 {
		return state, false, fmt.Errorf("saved window layout has unsupported version or invalid dimensions")
	}
	return saved, true, nil
}

func (w *windowLayoutWriter) observe(bounds cef.WindowBounds) error {
	if w == nil || w.path == "" {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if bounds.Minimized {
		return nil
	}
	if bounds.Maximized {
		w.state.Maximized = true
		return w.saveLocked()
	}
	if bounds.W < 320 || bounds.H < 240 {
		return nil
	}
	w.state.X, w.state.Y, w.state.Width, w.state.Height = bounds.X, bounds.Y, bounds.W, bounds.H
	w.state.Maximized = false
	return w.saveLocked()
}

func (w *windowLayoutWriter) saveLocked() error {
	if w.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(w.path), 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(w.state)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(w.path), ".window-layout-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err = tmp.Write(append(raw, '\n')); err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(name, w.path)
}

func newWindowLayoutWriter(path string, state windowLayoutState) *windowLayoutWriter {
	return &windowLayoutWriter{path: path, state: state}
}

func observeWindowLayout(host *cef.Host, writer *windowLayoutWriter, log *slog.Logger) <-chan struct{} {
	done := make(chan struct{})
	if host == nil || writer == nil || writer.path == "" {
		close(done)
		return done
	}
	return observeWindowLayoutEvents(host.WindowBoundsChanged(), host.WindowClosed(), writer.observe, log)
}

func observeWindowLayoutEvents(bounds <-chan cef.WindowBounds, closed <-chan struct{}, observe func(cef.WindowBounds) error, log *slog.Logger) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case current := <-bounds:
				if err := observe(current); err != nil {
					log.Warn("shell window layout save failed", "module", "shell", "cause", err)
				} else {
					log.Info("shell window layout saved", "module", "shell", "receipt", true,
						"x", current.X, "y", current.Y, "width", current.W, "height", current.H,
						"maximized", current.Maximized, "minimized", current.Minimized)
				}
			case <-closed:
				persistPendingWindowBounds(bounds, observe, log)
				return
			}
		}
	}()
	return done
}

func waitWindowLayoutObserver(done <-chan struct{}) {
	if done != nil {
		<-done
	}
}

func persistPendingWindowBounds(bounds <-chan cef.WindowBounds, observe func(cef.WindowBounds) error, log *slog.Logger) {
	for {
		select {
		case current := <-bounds:
			if err := observe(current); err != nil {
				log.Warn("shell window layout final save failed", "module", "shell", "cause", err)
			}
		default:
			return
		}
	}
}
