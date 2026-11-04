package onboardingworkspace

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

type ConfigReader func(context.Context) (uint64, workspace.Root, error)
type Picker func(context.Context, string) (string, bool, error)
type selection struct {
	view     seam.WorkspaceSelection
	cancel   context.CancelFunc
	sequence uint64
}
type Manager struct {
	ctx        context.Context
	stop       context.CancelFunc
	read       ConfigReader
	pick       Picker
	log        *slog.Logger
	mu         sync.Mutex
	wg         sync.WaitGroup
	closed     bool
	sequence   uint64
	selections map[string]*selection
	sink       atomic.Pointer[sinkBox]
}

type sinkBox struct{ sink seam.StateChangeSink }

// SetStateChangeSink gives the manager the sink a closed picker is reported through.
func (m *Manager) SetStateChangeSink(sink seam.StateChangeSink) { m.sink.Store(&sinkBox{sink: sink}) }

func New(ctx context.Context, read ConfigReader, pick Picker, log *slog.Logger) *Manager {
	ctx, stop := context.WithCancel(ctx)
	if log == nil {
		log = slog.Default()
	}
	return &Manager{ctx: ctx, stop: stop, read: read, pick: pick, log: log, selections: make(map[string]*selection)}
}
func validID(id string) bool {
	return id != "" && len(id) <= 128 && strings.IndexFunc(id, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) < 0
}
func (m *Manager) Read(ctx context.Context, id string) (seam.WorkspaceSnapshot, error) {
	if id != "" && !validID(id) {
		return seam.WorkspaceSnapshot{}, errors.New("Invalid repository selection identity.")
	}
	revision, root, err := m.read(ctx)
	if err != nil {
		return seam.WorkspaceSnapshot{}, errors.New("Current workspace settings could not be read.")
	}
	observed, probeErr := workspace.Resolve(ctx, root.Path)
	if ctx.Err() != nil {
		return seam.WorkspaceSnapshot{}, errors.New("Workspace observation timed out.")
	}
	result := seam.WorkspaceSnapshot{SchemaVersion: seam.OnboardingWorkspaceSchema, ConfigRevision: revision, Path: root.Path, Source: root.Source, RepositoryObserved: probeErr == nil && observed.Source == workspace.SourceGitToplevel, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	m.mu.Lock()
	if selected := m.selections[id]; selected != nil {
		value := selected.view
		result.Selection = &value
	} else if id != "" {
		result.SelectionError = "selection_not_found"
	}
	m.mu.Unlock()
	return result, nil
}
func (m *Manager) Choose(ctx context.Context, id string) (seam.WorkspaceSnapshot, error) {
	if !validID(id) {
		return seam.WorkspaceSnapshot{}, errors.New("Invalid repository selection identity.")
	}
	m.mu.Lock()
	existing := m.selections[id] != nil
	m.mu.Unlock()
	if existing {
		return m.Read(ctx, id)
	}
	revision, root, err := m.read(ctx)
	if err != nil {
		return seam.WorkspaceSnapshot{}, errors.New("Current workspace settings could not be read.")
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return seam.WorkspaceSnapshot{}, errors.New("The workspace chooser is shutting down.")
	}
	if m.selections[id] != nil {
		m.mu.Unlock()
		return m.Read(ctx, id)
	}
	var oldestID string
	var oldest uint64
	for key, item := range m.selections {
		if item.view.Status == "choosing" {
			m.mu.Unlock()
			return seam.WorkspaceSnapshot{}, errors.New("A repository picker is already open. Read its selection before opening another.")
		}
		if oldest == 0 || item.sequence < oldest {
			oldest, oldestID = item.sequence, key
		}
	}
	if len(m.selections) >= 16 {
		delete(m.selections, oldestID)
	}
	pickCtx, cancel := context.WithTimeout(m.ctx, 10*time.Minute)
	m.sequence++
	item := &selection{view: seam.WorkspaceSelection{CommandID: id, Status: "choosing", ConfigRevision: revision}, cancel: cancel, sequence: m.sequence}
	m.selections[id] = item
	m.wg.Add(1)
	m.mu.Unlock()
	m.log.Info("repository picker opened", "module", "config", "command_id", id, "config_revision", revision, "receipt", true)
	go m.run(pickCtx, item, root.Path)
	return m.Read(ctx, id)
}
func (m *Manager) run(ctx context.Context, item *selection, initial string) {
	defer m.wg.Done()
	defer item.cancel()
	path, cancelled, err := m.pick(ctx, initial)
	status, cause := "selected", ""
	var failure error
	if cancelled || ctx.Err() != nil {
		status = "cancelled"
	} else if err != nil {
		status, cause = "failed", "folder_picker_unavailable"
		failure = err
	}
	if status == "selected" {
		probeCtx, stop := context.WithTimeout(ctx, 5*time.Second)
		selected, selectionCause, probeErr := resolveSelection(probeCtx, path)
		stop()
		if probeErr != nil {
			status, cause, failure = "failed", selectionCause, probeErr
		} else {
			path = selected
		}
	}
	m.mu.Lock()
	if ctx.Err() != nil {
		status, cause = "cancelled", ""
		failure = nil
	}
	item.view.Status, item.view.Cause = seam.WorkspaceSelectionStatus(status), cause
	if status == "selected" {
		item.view.Path = path
	}
	m.mu.Unlock()
	attrs := []any{"module", "config", "command_id", item.view.CommandID, "status", status, "cause", cause, "receipt", true}
	if failure != nil {
		attrs = append(attrs, "error", failure)
	}
	m.log.Info("repository picker finished", attrs...)
	// The native dialog has closed and its result is in the selection: tell the page, which no longer polls for it.
	if box := m.sink.Load(); box != nil && box.sink != nil {
		box.sink.Changed(seam.StateTopicWorkspacePicker, item.view.CommandID, 0)
	}
}

func resolveSelection(ctx context.Context, path string) (string, string, error) {
	// Use accepted-work admission's directory validation before root discovery.
	if err := workspace.ValidatePath(path); err != nil {
		cause := "workspace_path_not_directory"
		var pathErr *os.PathError
		if !filepath.IsAbs(path) {
			cause = "workspace_path_not_absolute"
		} else if errors.As(err, &pathErr) {
			cause = "workspace_path_unavailable"
		}
		return "", cause, err
	}
	root, err := workspace.Resolve(ctx, path)
	if err != nil {
		return "", "workspace_resolution_failed", err
	}
	if root.Source == workspace.SourceGitToplevel {
		return root.Path, "", nil
	}
	return path, "", nil
}

func (m *Manager) Cancel(ctx context.Context, id string) (seam.WorkspaceSnapshot, error) {
	if !validID(id) {
		return seam.WorkspaceSnapshot{}, errors.New("Invalid repository selection identity.")
	}
	m.mu.Lock()
	item := m.selections[id]
	if item != nil && item.view.Status == "choosing" {
		item.cancel()
	}
	m.mu.Unlock()
	return m.Read(ctx, id)
}
func (m *Manager) Close() { m.mu.Lock(); m.closed = true; m.mu.Unlock(); m.stop(); m.wg.Wait() }
