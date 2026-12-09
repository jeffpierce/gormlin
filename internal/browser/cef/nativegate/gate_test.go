// Package nativegate tests the native show gate in internal/browser/cef
// (shim_lifecycle_window.c) without the CEF SDK: the C source is compiled
// with a small harness by the host C compiler.
package nativegate

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestHiddenProfileOwnsFirstShow(t *testing.T) {
	cc, err := exec.LookPath("cc")
	if err != nil && runtime.GOOS == "windows" {
		cc, err = exec.LookPath("gcc")
	}
	if err != nil {
		if runtime.GOOS == "windows" {
			t.Skip("no C compiler on PATH on this Windows runner; the gate is plain C and runs on Linux and macOS")
		}
		t.Fatalf("no C compiler: %v", err)
	}
	src, err := os.ReadFile(filepath.Join("..", "shim_lifecycle_window.c"))
	if err != nil {
		t.Fatal(err)
	}
	harness, err := os.ReadFile(filepath.Join("testdata", "show_gate_harness.c"))
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Replace(string(src), "#include \"shim_internal.h\"", "#include <stdlib.h>\n#include \"shim_lifecycle.h\"\nextern int shim_lifecycle_phase;\nvoid shim_lifecycle_changed(void);", 1)
	dir := t.TempDir()
	unit := filepath.Join(dir, "gate.c")
	if err := os.WriteFile(unit, []byte(body+"\n"+string(harness)), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "gate")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	cef, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(cc, "-std=c11", "-Wall", "-Werror", "-I", cef, "-o", bin, unit).CombinedOutput(); err != nil {
		t.Fatalf("compile: %v\n%s", err, out)
	}
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("gate harness: %v\n%s", err, out)
	}
}
