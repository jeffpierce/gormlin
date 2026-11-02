package jobcontrol

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/joboutput"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type noLauncher struct{}

func (noLauncher) Start(context.Context, seam.JobProcessSpec, seam.JobOutputSink) (seam.JobProcess, error) {
	return nil, os.ErrInvalid
}

// A job record naming a leftover sandbox folder has it removed once Recover
// finds the previous owner dead; other folders and live owners are untouched.
func TestRecoverReleasesLeftoverSandboxTempFolder(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	store := jobs.NewStore(h, log)
	mk := func(name string) string {
		dir, err := os.MkdirTemp("", name)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(dir) })
		return dir
	}
	dead, held, foreign := mk(sandboxTempPrefix), mk(sandboxTempPrefix), mk("other-")
	owner := seam.HostProcessIdentity{MachineID: "m", PID: 1, CreationToken: "old"}
	admit := func(dir string) {
		_, err := store.Admit(context.Background(), seam.JobStartIntent{Owner: owner, LaunchTemp: dir,
			Producer: seam.JobProducer{Kind: "agent", ConversationID: "c", StandingAgentID: "a", OperationID: seam.OpaqueID("o" + filepath.Base(dir)), ToolCallID: seam.OpaqueID("t" + filepath.Base(dir)), ConfigRevision: seam.ConfigRevisionString("1")}})
		if err != nil {
			t.Fatal(err)
		}
	}
	state := "alive"
	authority := func() *Authority {
		a, err := New(Options{Store: store, OutputStore: joboutput.NewStore(h, objects.Store{Root: t.TempDir()}, store, log), Launcher: noLauncher{},
			Owner: seam.HostProcessIdentity{MachineID: "m", PID: 2, CreationToken: "new"},
			Observe: func(context.Context, seam.HostProcessIdentity) seam.HostProcessObservation {
				return seam.HostProcessObservation{State: state}
			},
			Logger: log})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	admit(held)
	if _, err := authority().Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(held); err != nil {
		t.Fatalf("folder of a job whose owner is not confirmed dead was removed: %v", err)
	}
	admit(dead)
	admit(foreign)
	state = "dead"
	if _, err := authority().Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{dead, held} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("sandbox folder %q still present after recovery: %v", dir, err)
		}
	}
	if _, err := os.Stat(foreign); err != nil {
		t.Errorf("a non-sandbox folder was removed: %v", err)
	}
}
