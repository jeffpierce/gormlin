//go:build windows

package jobprocess

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// A command whose descendants all stay in the job sees no escapes, and the
// escape watch adds little to it: one line of numbers for the cost.
func TestNormalCommandSeesNoEscapes(t *testing.T) {
	logs := &lockedBuffer{}
	l := NewWithLogger(slog.New(slog.NewTextHandler(logs, nil)))
	cmd := filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
	// A child that runs 2 s: the watch scans on its cadence meanwhile.
	p := startOwned(t, l, cmd, &capture{}, "/c", "ping -n 3 127.0.0.1 >nul")
	exit := waitExit(t, p)
	data, _ := json.Marshal(exit)
	if strings.Contains(string(data), "escaped") || !exit.GroupEmpty {
		t.Fatalf("a contained command reported escapes or no group end: %s\n%s", data, logs.String())
	}
	cost := regexp.MustCompile(`escaped_seen=\d+|escape_scans=\d+|escape_scan_us=\d+`).FindAllString(logs.String(), -1)
	t.Logf("2 s contained child: %s", strings.Join(cost, " "))

	const runs = 20
	var total time.Duration
	for i := 0; i < runs; i++ {
		start := time.Now()
		q := startOwned(t, l, cmd, &capture{}, "/c", "exit 0")
		waitExit(t, q)
		total += time.Since(start)
		_ = q.Close()
	}
	t.Logf("cmd /c exit 0: start to observed end avg=%v over %d runs", total/runs, runs)
}

// A root that exits while a descendant that left the job still runs: the
// job is not over until that descendant ends, and the root-exit notice names
// it, as it names a running member.
func TestRootExitWaitsForEscapedDescendant(t *testing.T) {
	alias := filepath.Join(os.Getenv("LOCALAPPDATA"), `Microsoft\WindowsApps\pwsh.exe`)
	if _, err := os.Stat(alias); err != nil {
		t.Skip("no Microsoft Store pwsh alias on this machine")
	}
	logs := &lockedBuffer{}
	cmd := filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
	start := time.Now()
	p := startOwned(t, NewWithLogger(slog.New(slog.NewTextHandler(logs, nil))), cmd, &capture{}, "/c", "start", "/b", alias, "-NoProfile", "-Command", "Start-Sleep 4")
	var named string
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline) && named == ""; time.Sleep(100 * time.Millisecond) {
		if notice, ok := p.RootExitNotice(); ok {
			for _, d := range notice.Descendants {
				if strings.Contains(d.Image, "left the job") {
					named = d.Image
				}
			}
		}
	}
	exit := waitExit(t, p)
	data, _ := json.Marshal(exit)
	t.Logf("ended after %v; notice named %q; exit %s", time.Since(start), named, data)
	if named == "" || !exit.GroupEmpty || !exit.OutputDrainComplete || len(exit.EscapedSeen) == 0 || len(exit.EscapedSurvived) > 0 || time.Since(start) < 3*time.Second {
		t.Fatalf("root exit did not wait for the escaped descendant\n%s", logs.String())
	}
}
