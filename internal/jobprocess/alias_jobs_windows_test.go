//go:build windows

package jobprocess

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

// gormlin_bugs:135. A Microsoft Store pwsh runs every instance in one
// session-wide desktop-app environment. Launched through a job list, the first
// instance started that environment inside its own job, so every later job's
// pwsh was counted there too: the first job never emptied while others ran,
// and terminating it ended theirs. Each alias launch must stay in exactly its
// own job: it settles with its own exit, and its termination spares the other.
func TestPackagedAliasJobsStaySeparate(t *testing.T) {
	alias := filepath.Join(os.Getenv("LOCALAPPDATA"), `Microsoft\WindowsApps\pwsh.exe`)
	if _, err := os.Stat(alias); err != nil {
		t.Skip("no Microsoft Store pwsh alias on this machine")
	}
	spec := func(script string) seam.JobProcessSpec {
		return seam.JobProcessSpec{Executable: alias, Args: []string{"-NoProfile", "-NonInteractive", "-Command", script}, Env: os.Environ()}
	}
	l := NewWithLogger(nil)
	pair := func(first, second string) (*process, *process) {
		a := startJobListFixture(t, l, context.Background(), spec(first), nil)
		time.Sleep(400 * time.Millisecond)
		b := startJobListFixture(t, l, context.Background(), spec(second), nil)
		time.Sleep(300 * time.Millisecond)
		if inExactJob(t, b.root, a.job) {
			t.Fatal("a later alias launch is a member of the earlier job")
		}
		return a, b
	}
	alive := func(p *process) bool {
		wait, err := windows.WaitForSingleObject(p.root, 0)
		return err == nil && wait == uint32(windows.WAIT_TIMEOUT)
	}

	a, b := pair("Start-Sleep -Milliseconds 900; exit 3", "Start-Sleep 6")
	exit := waitJobListFixture(t, a)
	if exit.RootExitCode == nil || *exit.RootExitCode != 3 || !alive(b) {
		t.Fatalf("first job: exit=%+v later_job_alive=%v", exit, alive(b))
	}
	t.Log("first job settled with root_exit=3 while the later job ran")
	if err := b.Terminate(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitJobListFixture(t, b)

	a, b = pair("Start-Sleep 6", "Start-Sleep 6")
	if err := a.Terminate(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitJobListFixture(t, a)
	time.Sleep(300 * time.Millisecond)
	if !alive(b) {
		t.Fatal("terminating the first job ended the later job's process")
	}
	t.Log("terminating the first job spared the later job's process")
	if err := b.Terminate(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitJobListFixture(t, b)
}
