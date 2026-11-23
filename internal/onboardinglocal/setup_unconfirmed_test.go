package onboardinglocal

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Other kinds of job are written all the time; reading the setup list must
// not care. Before, any write during a scan made the list fail with
// "Setup job storage could not be confirmed".
func TestSetupListAndReadSucceedWhileOtherJobsAreWritten(t *testing.T) {
	manager, _, _, consent := setupSyntheticManager(t)
	if _, err := startSetup(manager, "first", consent); err != nil {
		t.Fatal(err)
	}
	setupSyntheticWait(t, manager, "first")
	store := manager.setupJobs
	for i := 0; i < 300; i++ { // enough other envelopes that a scan takes a while
		if err := store.Write(jobfiles.Job{ID: fmt.Sprintf("other-%d", i), Kind: "command", State: jobfiles.StateFailed, Body: json.RawMessage(`{}`)}); err != nil {
			t.Fatal(err)
		}
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			_ = store.Write(jobfiles.Job{ID: fmt.Sprintf("other-%d", i%300), Kind: "command", State: jobfiles.StateFailed, Body: json.RawMessage(fmt.Sprintf(`{"n":%d}`, i))})
		}
	}()
	defer func() { close(stop); <-done }()
	for i := 0; i < 20; i++ {
		page, err := manager.ListSetupJobsForPrincipal(context.Background(), setupTestPrincipal, "", 0)
		if err != nil || len(page.Jobs) != 1 || !page.TotalExact || page.ConfigurationError != "" {
			t.Fatalf("list %d: err=%v page=%+v", i, err, page)
		}
		if _, err := readSetup(manager, ""); err != nil {
			t.Fatalf("read %d: %v", i, err)
		}
	}
}

// A setup whose outcome or cleanup is unconfirmed used to refuse every new
// start ("setup_recovery_required"). It is only local work: a new one starts.
func TestSetupStartsWhileAnEarlierSetupIsUnconfirmed(t *testing.T) {
	manager, _, _, consent := setupSyntheticManager(t)
	earlier := consent
	earlier.Action = "install"
	body, err := json.Marshal(setupJobBody{Version: 1, PrincipalID: setupTestPrincipal, CommandID: "earlier", Consent: setupConsentFrom(earlier),
		Operation:   seam.LocalModelOperation{OperationID: "earlier", Kind: seam.LocalModelEmbeddingSetup, Stage: "install_launch", Model: consent.Model, Status: seam.LocalModelInterrupted, Endpoint: consent.Endpoint, ConfigRevision: consent.ConfigRevision},
		EffectPhase: "install", EffectState: "unconfirmed", CleanupUnconfirmed: true, CleanupAtRisk: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.setupJobs.Write(jobfiles.Job{ID: setupJobID(setupTestPrincipal, "earlier"), Kind: SetupJobKind, State: jobfiles.StateInterrupted, Body: body}); err != nil {
		t.Fatal(err)
	}
	if page, err := manager.ListSetupJobsForPrincipal(context.Background(), setupTestPrincipal, "", 0); err != nil || len(page.Jobs) != 1 {
		t.Fatalf("the unconfirmed setup is listed: err=%v page=%+v", err, page)
	}
	if _, err := startSetup(manager, "second", consent); err != nil {
		t.Fatalf("a new setup was refused because an earlier one is unconfirmed: %v", err)
	}
	if result := setupSyntheticWait(t, manager, "second"); result.Status != "succeeded" {
		t.Fatalf("result=%+v", result)
	}
}

// Starting while other jobs are written moves the jobs stamp between the
// start's read of it and its create; the create is retried with the current
// stamp instead of failing the start.
func TestSetupStartSucceedsWhileOtherJobsAreWritten(t *testing.T) {
	manager, _, _, consent := setupSyntheticManager(t)
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			_ = manager.setupJobs.Write(jobfiles.Job{ID: fmt.Sprintf("other-%d", i%20), Kind: "command", State: jobfiles.StateFailed, Body: json.RawMessage(`{}`)})
			time.Sleep(5 * time.Millisecond) // a busy writer, not a spin
		}
	}()
	defer func() { close(stop); <-done }()
	for i := 0; i < 5; i++ {
		id := fmt.Sprintf("start-%d", i)
		if _, err := startSetup(manager, id, consent); err != nil {
			t.Fatalf("start %d: %v", i, err)
		}
		setupSyntheticWait(t, manager, id)
	}
}

// A write that did not land is not a success: the guard reads the file back
// and only a file holding the attempted bytes counts. The next attempt writes it.
func TestSetupWriteGuardNeverReportsAFailedWriteAsDone(t *testing.T) {
	manager, _, _, consent := setupSyntheticManager(t)
	store := manager.setupJobs
	jobID := setupJobID(setupTestPrincipal, "guarded")
	body, _ := json.Marshal(setupJobBody{Version: 1, PrincipalID: setupTestPrincipal, CommandID: "guarded", Consent: setupConsentFrom(consent),
		Operation: seam.LocalModelOperation{OperationID: "guarded", Kind: seam.LocalModelEmbeddingSetup, Status: seam.LocalModelQueued}})
	attempt, err := beginSetupPinnedAttempt(store, jobID)
	if err != nil {
		t.Fatal(err)
	}
	defer attempt.close()
	if err := attempt.setPrepared(jobfiles.PrepareAbsentJob(jobfiles.Job{ID: jobID, Kind: SetupJobKind, State: jobfiles.StateRunning, Body: body})); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareSetupWriteGuard(context.Background(), store, attempt); err == nil {
		t.Fatal("a write that never landed was reported as written")
	}
	if created, _, err := attempt.create(context.Background(), manager.log); err != nil || !created {
		t.Fatalf("the next attempt did not write it: created=%v err=%v", created, err)
	}
	if _, err := prepareSetupWriteGuard(context.Background(), store, attempt); err != nil {
		t.Fatalf("a landed write was not confirmed: %v", err)
	}
}

type gatedPullTransport struct {
	inner   http.RoundTripper
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (g *gatedPullTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path == "/api/pull" {
		g.once.Do(func() { close(g.started) })
		<-g.release
	}
	return g.inner.RoundTrip(r)
}

// A second pull for a model that is already being pulled is refused in plain
// words with the running setup's id; the first keeps running.
func TestSetupSecondPullSaysAlreadyPulling(t *testing.T) {
	manager, transport, _, consent := setupSyntheticManager(t)
	gate := &gatedPullTransport{inner: transport, started: make(chan struct{}), release: make(chan struct{})}
	manager.client = &http.Client{Transport: gate}
	manager.downloadClient = &http.Client{Transport: gate}
	if _, err := startSetup(manager, "running", consent); err != nil {
		t.Fatal(err)
	}
	select {
	case <-gate.started:
	case <-time.After(3 * time.Second):
		t.Fatal("the pull did not start")
	}
	_, err := startSetup(manager, "again", consent)
	if typedCause(err, "") != "setup_busy" || err == nil || !strings.Contains(err.Error(), "Already pulling "+consent.Model) || !strings.Contains(err.Error(), "running") {
		t.Fatalf("second pull: %v", err)
	}
	close(gate.release)
	if result := setupSyntheticWait(t, manager, "running"); result.Status != "succeeded" {
		t.Fatalf("result=%+v", result)
	}
	_ = io.Discard
}
