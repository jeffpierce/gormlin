//go:build linux

package sandbox

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// A desktop session bus listening in the user runtime folder is invisible to a
// confined child at both tiers, and its address never reaches the child.
func TestConfinedChildCannotReachTheSessionBus(t *testing.T) {
	f := newFixture(t)
	run := os.Getenv("XDG_RUNTIME_DIR")
	if err := os.MkdirAll(run, 0o700); err != nil {
		t.Fatal(err)
	}
	bus := filepath.Join(run, "bus")
	listener, err := net.Listen("unix", bus)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+bus)
	probe := `if [ -S "` + bus + `" ]; then echo bus-visible; else echo bus-hidden; fi; echo "addr=$DBUS_SESSION_BUS_ADDRESS"; echo "entries=$(ls -A "` + run + `" | wc -l)"`
	// The host's real session bus, when this machine runs one, is hidden too.
	real := filepath.Join("/run/user", strconv.Itoa(os.Getuid()), "bus")
	if _, err := os.Stat(real); err == nil {
		probe += `; if [ -e "` + real + `" ]; then echo host-bus-visible; else echo host-bus-hidden; fi`
	}
	for _, full := range []bool{false, true} {
		out, err := f.run(t, full, probe)
		if err != nil {
			t.Fatalf("probe failed (full=%v): %v %s", full, err, out)
		}
		t.Logf("full=%v: %s", full, strings.ReplaceAll(strings.TrimSpace(out), "\n", " | "))
		if !strings.Contains(out, "bus-hidden") || !strings.Contains(out, "addr=\n") || !strings.Contains(out, "entries=0") || strings.Contains(out, "visible") {
			t.Fatalf("child reached the session bus (full=%v): %q", full, out)
		}
	}
}
