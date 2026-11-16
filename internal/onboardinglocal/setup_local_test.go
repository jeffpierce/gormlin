package onboardinglocal

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type fixtureInstaller struct{ installs atomic.Int32 }

func (f *fixtureInstaller) observe(context.Context, *Manager, *operation) installObservation {
	return installObservation{platform: "windows", state: "installed", appPath: `C:\fixture\ollama.exe`}
}

func TestEmbeddingSetupRequiresReviewAfterConfigChange(t *testing.T) {
	var configMu sync.Mutex
	revision, configured := uint64(1), "embed-a"
	var inventoryMu sync.Mutex
	inventory := map[string]string{}
	var pulled []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			inventoryMu.Lock()
			rows := make([]map[string]string, 0, len(inventory))
			for name, digest := range inventory {
				rows = append(rows, map[string]string{"name": name, "digest": digest})
			}
			inventoryMu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"models": rows})
		case "/api/pull":
			var body struct {
				Model string `json:"model"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode pull: %v", err)
			}
			inventoryMu.Lock()
			pulled = append(pulled, body.Model)
			inventory[body.Model] = "sha256:" + body.Model
			inventoryMu.Unlock()
			if body.Model == "embed-a" {
				configMu.Lock()
				revision, configured = 2, "embed-b"
				configMu.Unlock()
			}
			_, _ = w.Write([]byte("{\"status\":\"success\"}\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	manager := New(context.Background(), nil, nil)
	defer manager.Close()
	bindSetupJobs(t, manager)
	manager.installer = &fixtureInstaller{}
	manager.SetEmbeddingSetupConfig(func(context.Context) (uint64, string, string, error) {
		configMu.Lock()
		defer configMu.Unlock()
		return revision, server.URL, configured, nil
	})
	accepted, err := startSetup(manager, "config-change", seam.LocalModelSetupConsent{Action: "pull", ConfigRevision: 1, Endpoint: server.URL, Model: "embed-a"})
	if err != nil {
		t.Fatal(err)
	}
	op := setupOperation(manager, accepted.Operation.OperationID)
	if op == nil {
		t.Fatal("accepted setup operation is not live")
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		manager.mu.Lock()
		view := op.view
		manager.mu.Unlock()
		if view.Status == "failed" {
			inventoryMu.Lock()
			got := append([]string(nil), pulled...)
			inventoryMu.Unlock()
			if view.Cause != "setup_changed" || len(got) != 1 || got[0] != "embed-a" || view.Model != "embed-a" {
				t.Fatalf("pull sequence=%v final operation=%#v", got, view)
			}
			return
		}
		if view.Status == "succeeded" || view.Status == "cancelled" {
			t.Fatalf("unexpected setup result: %#v", view)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("setup did not settle after the host configuration changed")
}

func TestInstallerDownloadFollowsOfficialRedirectWithoutApplicationSizeCap(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/official" {
			http.Redirect(w, r, "/release", http.StatusTemporaryRedirect)
			return
		}
		_, _ = w.Write([]byte("installer fixture"))
	}))
	defer server.Close()
	manager := New(context.Background(), nil, nil)
	defer manager.Close()
	path := filepath.Join(t.TempDir(), "installer.bin")
	if err := downloadFile(context.Background(), manager.downloadClient, server.URL+"/official", path); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(path)
	if err != nil || string(contents) != "installer fixture" {
		t.Fatalf("redirected installer contents = %q, %v", contents, err)
	}
}

func (f *fixtureInstaller) install(context.Context, *Manager, *operation) error {
	f.installs.Add(1)
	return nil
}
func (*fixtureInstaller) start(context.Context, *Manager, *operation, string) error { return nil }

type ownedServeFixture struct{ executable string }

func (*ownedServeFixture) observe(context.Context, *Manager, *operation) installObservation {
	return installObservation{platform: "windows", state: "installed", appPath: `C:\fixture\ollama.exe`}
}
func (*ownedServeFixture) install(context.Context, *Manager, *operation) error { return nil }
func (f *ownedServeFixture) start(ctx context.Context, m *Manager, op *operation, _ string) error {
	return startOwnedCommand(ctx, m, op, f.executable, "-NoProfile", "-NonInteractive", "-Command", "Start-Sleep -Seconds 30")
}

func TestEmbeddingSetupPullsConfiguredModelAndVerifiesDigest(t *testing.T) {
	var pulled atomic.Value
	var present atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			if present.Load() {
				_, _ = w.Write([]byte(`{"models":[{"name":"embed:latest","digest":"sha256:fixture"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"models":[]}`))
		case "/api/pull":
			var body struct {
				Model string `json:"model"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode pull: %v", err)
			}
			pulled.Store(body.Model)
			present.Store(true)
			_, _ = w.Write([]byte("{\"status\":\"success\"}\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	manager := New(context.Background(), nil, nil)
	defer manager.Close()
	bindSetupJobs(t, manager)
	installer := &fixtureInstaller{}
	manager.installer = installer
	manager.SetEmbeddingSetupConfig(func(context.Context) (uint64, string, string, error) {
		return 7, server.URL, "embed", nil
	})
	setup, err := readSetup(manager, "")
	if err != nil || setup.SetupState == nil || setup.SetupState.EndpointScope != "local" {
		t.Fatalf("initial setup read = %#v, %v", setup.SetupState, err)
	}
	accepted, err := startSetup(manager, "fixture-command", seam.LocalModelSetupConsent{Action: "pull", ConfigRevision: 7, Endpoint: server.URL, Model: "embed"})
	if err != nil || accepted.Operation == nil || accepted.Operation.Kind != "embedding_setup" {
		t.Fatalf("setup admission = %#v, %v", accepted.Operation, err)
	}
	reconnected, err := readSetup(manager, "")
	if err != nil || reconnected.Operation == nil || reconnected.Operation.OperationID != accepted.Operation.OperationID {
		t.Fatalf("bare setup reconnect = %#v, %v", reconnected.Operation, err)
	}
	// An id with no retained setup job for this operator is reported as not
	// found and never attaches to the live operation.
	missing, err := readSetup(manager, "unknown-operation")
	if typedCause(err, "") != "operation_not_found" || missing.Operation != nil {
		t.Fatalf("missing setup reconnect = %#v, %v", missing, err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		result, err := readSetup(manager, accepted.Operation.OperationID)
		if err != nil {
			t.Fatal(err)
		}
		if result.Operation.Status == "succeeded" {
			if result.SetupState.EmbeddingState != "present" || result.SetupState.Digest != "sha256:fixture" || pulled.Load() != "embed" {
				t.Fatalf("verified setup = %#v, pull=%v", result.SetupState, pulled.Load())
			}
			if installer.installs.Load() != 0 {
				t.Fatalf("installed unexpectedly: %d", installer.installs.Load())
			}
			return
		}
		if result.Operation.Status == "failed" || result.Operation.Status == "cancelled" {
			t.Fatalf("setup ended %s: %s", result.Operation.Status, result.Operation.Cause)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("setup did not finish within fixture observation window")
}

func TestSetupCancelAndCloseTerminateOnlyOwnedServeProcess(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the observed process handle uses the Windows job-object launcher")
	}
	powershell, err := exec.LookPath("powershell.exe")
	if err != nil {
		t.Skip("PowerShell is unavailable")
	}
	for _, shutdown := range []string{"cancel", "close"} {
		t.Run(shutdown, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
			}))
			defer server.Close()
			manager := New(context.Background(), nil, nil)
			bindSetupJobs(t, manager)
			manager.SetEmbeddingSetupConfig(func(context.Context) (uint64, string, string, error) {
				return 1, server.URL, "embed", nil
			})
			manager.installer = &ownedServeFixture{executable: powershell}
			accepted, err := startSetup(manager, "owned-"+shutdown, seam.LocalModelSetupConsent{Action: "start", ConfigRevision: 1, Endpoint: server.URL, Model: "embed"})
			if err != nil {
				t.Fatal(err)
			}
			var process seam.JobProcess
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				manager.mu.Lock()
				for owned := range manager.ownedProcesses {
					process = owned
					break
				}
				manager.mu.Unlock()
				if process != nil {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if process == nil {
				manager.Close()
				t.Fatal("owned serve process was not registered")
			}
			if shutdown == "cancel" {
				_, err = manager.CancelSetupForPrincipal(context.Background(), setupTestPrincipal, accepted.Operation.OperationID)
				if err != nil {
					t.Fatal(err)
				}
			} else {
				manager.Close()
			}
			waitCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			exit, err := process.Wait(waitCtx)
			if err != nil || !exit.RootExited || !exit.GroupEmpty {
				t.Fatalf("owned process exit = %#v, %v", exit, err)
			}
			op := setupOperation(manager, accepted.Operation.OperationID)
			if op == nil {
				t.Fatal("setup operation is no longer live")
			}
			select {
			case <-op.done:
			case <-waitCtx.Done():
				t.Fatal("setup operation did not settle")
			}
			if op.view.Status != "cancelled" {
				t.Fatalf("setup status after %s = %s", shutdown, op.view.Status)
			}
			manager.Close()
		})
	}
}
