package onboardinglocal

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// This client is installed at construction, before any Manager exists. It
// cannot open a socket even if a future fixture invokes a client too early.
type setupDenyNetwork struct{}

func (setupDenyNetwork) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("test network denied")
}

type setupSyntheticTransport struct {
	unreachable atomic.Bool
	remote      atomic.Bool
	present     atomic.Bool
	pulls       atomic.Int32
}

func (f *setupSyntheticTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if f.unreachable.Load() {
		return &http.Response{StatusCode: 404, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("synthetic unavailable")), Request: r}, nil
	}
	body := `{"models":[]}`
	if r.URL.Path == "/api/tags" && f.remote.Load() {
		body = `{"models":[{"name":"embed:latest","digest":"sha256:remote","remote_model":"embed","remote_host":"https://example.invalid"}]}`
	} else if r.URL.Path == "/api/tags" && f.present.Load() {
		body = `{"models":[{"name":"embed:latest","digest":"sha256:fixture"}]}`
	} else if r.URL.Path == "/api/pull" {
		f.pulls.Add(1)
		f.present.Store(true)
		body = "{\"status\":\"success\"}\n"
	}
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

type setupSyntheticInstaller struct {
	installs atomic.Int32
	failure  error
}

func (*setupSyntheticInstaller) observe(context.Context, *Manager, *operation) installObservation {
	return installObservation{platform: "linux", state: "missing", available: true}
}
func (f *setupSyntheticInstaller) install(context.Context, *Manager, *operation) error {
	f.installs.Add(1)
	return f.failure
}
func (*setupSyntheticInstaller) start(context.Context, *Manager, *operation, string) error {
	return nil
}

func setupSyntheticManager(t *testing.T) (*Manager, *setupSyntheticTransport, *setupSyntheticInstaller, seam.LocalModelSetupConsent) {
	t.Helper()
	transport, installer := &setupSyntheticTransport{}, &setupSyntheticInstaller{}
	deny := &http.Client{Transport: setupDenyNetwork{}}
	manager := newManager(context.Background(), nil, nil, deny, deny)
	manager.client = &http.Client{Transport: transport}
	manager.downloadClient = &http.Client{Transport: transport}
	manager.installer = installer
	consent := seam.LocalModelSetupConsent{Action: "pull", ConfigRevision: 7, Endpoint: "http://127.0.0.1:11434", Model: "embed"}
	manager.SetEmbeddingSetupConfig(func(context.Context) (uint64, string, string, error) { return 7, consent.Endpoint, consent.Model, nil })
	t.Cleanup(manager.Close)
	return manager, transport, installer, consent
}

func setupSyntheticWait(t *testing.T, manager *Manager, id string) seam.LocalModelOperation {
	t.Helper()
	manager.mu.Lock()
	op := manager.ops[id]
	manager.mu.Unlock()
	if op == nil {
		t.Fatal("operation not found")
	}
	select {
	case <-op.done:
	case <-time.After(3 * time.Second):
		t.Fatal("operation did not settle")
	}
	manager.mu.Lock()
	result := op.view
	manager.mu.Unlock()
	return result
}

func TestSetupReachableDaemonSkipsInstall(t *testing.T) {
	manager, transport, installer, consent := setupSyntheticManager(t)
	if _, err := manager.StartEmbeddingSetup(context.Background(), "reachable", consent); err != nil {
		t.Fatal(err)
	}
	result := setupSyntheticWait(t, manager, "reachable")
	if result.Status != "succeeded" || transport.pulls.Load() != 1 || installer.installs.Load() != 0 {
		t.Fatalf("result=%+v pulls=%d installs=%d", result, transport.pulls.Load(), installer.installs.Load())
	}
}

func TestSetupRemoteRowDoesNotPull(t *testing.T) {
	manager, transport, installer, consent := setupSyntheticManager(t)
	transport.remote.Store(true)
	snapshot, err := manager.ReadSetup(context.Background(), "")
	if err != nil || snapshot.SetupState.EmbeddingState != "remote" || snapshot.SetupState.Digest != "" {
		t.Fatalf("remote state=%+v err=%v", snapshot.SetupState, err)
	}
	if _, err := manager.StartEmbeddingSetup(context.Background(), "remote", consent); err != nil {
		t.Fatal(err)
	}
	result := setupSyntheticWait(t, manager, "remote")
	if result.Status != "failed" || result.Cause != "embedding_remote" || transport.pulls.Load() != 0 || installer.installs.Load() != 0 {
		t.Fatalf("result=%+v", result)
	}
}

func TestSetupChangedActionDoesNotInstall(t *testing.T) {
	manager, transport, installer, consent := setupSyntheticManager(t)
	transport.unreachable.Store(true)
	if _, err := manager.StartEmbeddingSetup(context.Background(), "changed", consent); err != nil {
		t.Fatal(err)
	}
	result := setupSyntheticWait(t, manager, "changed")
	if result.Status != "failed" || result.Cause != "setup_changed" || installer.installs.Load() != 0 || transport.pulls.Load() != 0 {
		t.Fatalf("result=%+v", result)
	}
}

func TestSetupInstallerCauseRetained(t *testing.T) {
	manager, transport, installer, consent := setupSyntheticManager(t)
	transport.unreachable.Store(true)
	installer.failure = &Error{Cause: "installer_signature_invalid", Message: "signature check failed"}
	consent.Action = "install"
	if _, err := manager.StartEmbeddingSetup(context.Background(), "signature", consent); err != nil {
		t.Fatal(err)
	}
	result := setupSyntheticWait(t, manager, "signature")
	if result.Status != "failed" || result.Cause != "installer_signature_invalid" || installer.installs.Load() != 1 {
		t.Fatalf("result=%+v", result)
	}
}

func TestSetupRejectsChangedTarget(t *testing.T) {
	manager, transport, installer, consent := setupSyntheticManager(t)
	consent.Model = "older-model"
	_, err := manager.StartEmbeddingSetup(context.Background(), "stale", consent)
	if typedCause(err, "") != "configuration_changed" || transport.pulls.Load() != 0 || installer.installs.Load() != 0 {
		t.Fatalf("error=%v", err)
	}
}
