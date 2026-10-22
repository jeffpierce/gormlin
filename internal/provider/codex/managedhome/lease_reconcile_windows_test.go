//go:build windows

package managedhome

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/hostprocess"
	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The app-server fixture is a real subprocess inside the production named job.
// It performs only initialize/initialized and never calls a model or account.
func TestLeaseRecoveryProcessFixture(t *testing.T) {
	if os.Getenv("GORMLIN_LEASE_PROCESS_FIXTURE") != "1" {
		return
	}
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		var request struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(sc.Bytes(), &request) != nil || request.Method != "initialize" {
			continue
		}
		cwd, err := os.Getwd()
		if err != nil {
			os.Exit(2)
		}
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"id": request.ID, "result": map[string]any{"codexHome": cwd}})
	}
	os.Exit(0)
}

// Protect the real Windows observation: an emptied named job can precede the
// exact child handle's signaled state. A new acquire must settle that transition
// itself instead of returning an operator failure or needing a host restart.
func TestSameProcessLeaseReacquireSettlesExactChildDeath(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	m, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	affinity, err := seam.NewCodexNativeHomeAffinity("lease-regression-account", "lease-regression-pin", 1)
	if err != nil {
		t.Fatal(err)
	}
	h, err := m.Prepare(ctx, affinity)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := h.AcquireAtomicJob(ctx, "qualification")
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	env := []string{"GORMLIN_LEASE_PROCESS_FIXTURE=1"}
	for _, name := range []string{"SYSTEMROOT", "WINDIR", "PATH", "TEMP", "TMP"} {
		if value := os.Getenv(name); value != "" {
			env = append(env, name+"="+value)
		}
	}
	conn, err := appserver.Dial(ctx, appserver.Options{Binary: binary, Dir: h.Path(), Env: env,
		RequireProcessTree: true, ProcessTreeName: lease.JobName(),
		OnProcessStarted: func(id appserver.ProcessIdentity) error {
			return lease.ObserveProcessIdentity(id.PID, id.CreationToken)
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	identity, err := hostprocess.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	child := conn.ProcessIdentity()
	identity.PID, identity.CreationToken = uint32(child.PID), child.CreationToken
	if err := lease.Abandon(); err != nil {
		t.Fatal(err)
	}
	next, err := h.AcquireAtomicJob(ctx, "qualification")
	if err != nil {
		t.Fatalf("same-session acquire required external retry: %v", err)
	}
	defer next.Release()
	if observed := hostprocess.Observe(ctx, identity); observed.State != "dead" {
		t.Fatalf("home was granted before its exact old child died: state=%s cause=%s", observed.State, observed.Reason)
	}
}
