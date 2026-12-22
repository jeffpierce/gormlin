//go:build windows

package nativegate

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The guard for Chromium's own top-level windows (menus, lists, dialogs)
// marks only those that belong to a Secure page. The real sources run against
// real windows kept off the screen.
func TestTransientGuardFollowsTheOwningPage(t *testing.T) {
	cc, err := exec.LookPath("gcc")
	if err != nil {
		t.Skip("no C compiler on PATH on this Windows runner")
	}
	var unit strings.Builder
	unit.WriteString("#include \"transients_prelude.h\"\n")
	for _, name := range []string{"shim_lifecycle_window.c", "shim_secure_transients_windows.c"} {
		src, err := os.ReadFile(filepath.Join("..", name))
		if err != nil {
			t.Fatal(err)
		}
		unit.WriteString(strings.Replace(string(src), "#include \"shim_internal.h\"", "", 1) + "\n")
	}
	unit.WriteString("#include \"transients_harness.h\"\n")
	dir := t.TempDir()
	file, bin := filepath.Join(dir, "transients.c"), filepath.Join(dir, "transients.exe")
	if err := os.WriteFile(file, []byte(unit.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	cef, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(cc, "-std=gnu11", "-Wall", "-I", cef, "-I", filepath.Join(cef, "nativegate", "testdata"),
		"-o", bin, file, "-lcomctl32", "-ldwmapi", "-luser32").CombinedOutput()
	if err != nil {
		t.Fatalf("compile: %v\n%s", err, out)
	}
	out, err = exec.Command(bin).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("transient guard: %v\n%s", err, out)
	}
}
