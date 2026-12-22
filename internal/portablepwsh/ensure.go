//go:build windows

package portablepwsh

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	moduleName   = "tools.exec"
	manifestFile = "gormlin-install.json"
	// hkcuKey is the empty key the hook shows as HKEY_CURRENT_USER.
	hkcuKey      = `Software\Gormlin\ProjectHKCU`
	noteInterval = 500 * time.Millisecond
)

// Manager installs the pinned PowerShell on first use and hands out its path.
type Manager struct {
	root    string // holds one folder per installed version
	log     *slog.Logger
	release release
	hkcuKey string
	client  *http.Client
	stall   time.Duration // a transfer with no data for this long is cut
	retry   time.Duration // pause before the second attempt, doubled after

	mu       sync.Mutex
	flight   *flight
	sweeping sync.Mutex
}

// flight is the one install every concurrent caller waits for.
type flight struct {
	done chan struct{}
	note atomic.Pointer[string]
	rt   Runtime
	err  error
}

func (f *flight) say(note string) { f.note.Store(&note) }

// New returns the manager for the installs under root. It touches nothing
// until Ensure. root must lie outside the data root, which Project commands
// cannot read, and outside every folder they can write.
func New(root string, log *slog.Logger) *Manager {
	if log == nil {
		log = slog.Default()
	}
	return &Manager{root: root, log: log, release: pinnedRelease(), hkcuKey: hkcuKey,
		client: httpsClient(), stall: time.Minute, retry: 2 * time.Second}
}

// Ensure returns the ready PowerShell, installing it first when it is not
// there. Concurrent callers share one install. progress, when not nil, gets
// short status lines meanwhile. A caller whose ctx ends stops waiting; the
// install goes on for the next one. Every other error is an *Error.
func (m *Manager) Ensure(ctx context.Context, progress func(string)) (Runtime, error) {
	if rt, ok := m.ready(); ok {
		if err := m.createEmptyKey(); err != nil {
			return Runtime{}, m.refuse(ctx, m.failure(StageRegistry, err))
		}
		go m.sweep()
		return rt, nil
	}
	f, joined := m.join()
	m.log.InfoContext(ctx, "project PowerShell is being installed; the command waits", "module", moduleName, "receipt", true,
		"version", m.release.Version, "joined_running_install", joined)

	ticker := time.NewTicker(noteInterval)
	defer ticker.Stop()
	for {
		if note := f.note.Load(); note != nil && progress != nil {
			progress(*note)
		}
		select {
		case <-f.done:
			if f.err != nil {
				return Runtime{}, m.refuse(ctx, f.err)
			}
			go m.sweep()
			return f.rt, nil
		case <-ctx.Done():
			return Runtime{}, ctx.Err()
		case <-ticker.C:
		}
	}
}

// join returns the running install, or starts one.
func (m *Manager) join() (f *flight, joined bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.flight != nil {
		return m.flight, true
	}
	f = &flight{done: make(chan struct{})}
	m.flight = f
	go func() {
		// A caller that saw no install just before the last one was published
		// lands here; the install is ready then.
		if rt, ok := m.ready(); ok {
			f.rt, f.err = rt, nil
		} else {
			f.rt, f.err = m.install(f)
		}
		m.mu.Lock()
		m.flight = nil
		m.mu.Unlock()
		close(f.done)
	}()
	return f, false
}

func (m *Manager) refuse(ctx context.Context, err error) error {
	stage := Stage("")
	var typed *Error
	if errors.As(err, &typed) {
		stage = typed.Stage
	}
	m.log.WarnContext(ctx, "project command refused: no project PowerShell", "module", moduleName, "receipt", true,
		"version", m.release.Version, "stage", string(stage), "cause", err.Error(), "effect", "command not started; no other PowerShell is used")
	return err
}

// manifest is written into an install before it is published.
type manifest struct {
	Version       string    `json:"version"`
	Arch          string    `json:"arch"`
	ArchiveSHA256 string    `json:"archive_sha256"`
	HookSHA256    string    `json:"hook_source_sha256"`
	Dir           string    `json:"dir"` // pwsh.runtimeconfig.json names the hook by this path
	InstalledAt   time.Time `json:"installed_at"`
}

// ready reports the published install of exactly this release and hook.
func (m *Manager) ready() (Runtime, bool) {
	dir := m.dir()
	rt := Runtime{Version: m.release.Version, Dir: dir, Pwsh: filepath.Join(dir, "pwsh.exe"),
		Hook: filepath.Join(dir, hookFile), hkcuKey: m.hkcuKey}
	raw, err := os.ReadFile(filepath.Join(dir, manifestFile))
	var got manifest
	if err != nil || json.Unmarshal(raw, &got) != nil {
		return Runtime{}, false
	}
	if got.ArchiveSHA256 != m.release.SHA256 || got.HookSHA256 != hookSourceSHA256() || got.Dir != dir {
		return Runtime{}, false
	}
	for _, path := range []string{rt.Pwsh, rt.Hook} {
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
			return Runtime{}, false
		}
	}
	return rt, true
}

// createEmptyKey makes the key the hook shows and lets app containers read it,
// which the Project sandbox is one of. It holds nothing.
func (m *Manager) createEmptyKey() error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, m.hkcuKey, registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	name := `CURRENT_USER\` + m.hkcuKey
	sd, err := windows.GetNamedSecurityInfo(name, windows.SE_REGISTRY_KEY, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	if strings.Contains(sd.String(), "KR;;;AC)") {
		return nil
	}
	containers, err := windows.StringToSid("S-1-15-2-1") // ALL APPLICATION PACKAGES
	if err != nil {
		return err
	}
	old, _, err := sd.DACL()
	if err != nil {
		return err
	}
	dacl, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{
		AccessPermissions: windows.KEY_READ, AccessMode: windows.GRANT_ACCESS,
		Trustee: windows.TRUSTEE{TrusteeForm: windows.TRUSTEE_IS_SID, TrusteeType: windows.TRUSTEE_IS_WELL_KNOWN_GROUP, TrusteeValue: windows.TrusteeValueFromSID(containers)},
	}}, old)
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(name, windows.SE_REGISTRY_KEY, windows.DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}
