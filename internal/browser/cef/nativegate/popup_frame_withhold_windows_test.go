//go:build windows

package nativegate

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// A secure popup that lost capture protection and could not be closed keeps
// its page and title hidden until its window is protected again. The real
// window procedure runs on a real window that is never put on screen.
func TestPopupProtectionLostKeepsThePageHidden(t *testing.T) {
	cc, err := exec.LookPath("gcc")
	if err != nil {
		t.Skip("no C compiler on PATH on this Windows runner")
	}
	unit := "#include \"popup_frame_withhold_prelude.h\"\n"
	for _, fn := range []struct{ file, name string }{
		{"shim_secure_capture_windows.c", "int shim_secure_capture_showing_message"},
		{"shim_secure_capture_windows.c", "int shim_secure_capture_popup_frame_message"},
		{"shim_popup_frame_adopt_windows.c", "void shim_popup_frame_title"},
		{"shim_popup_frame_adopt_windows.c", "void shim_popup_frame_withhold"},
		{"shim_popup_frame_windows.c", "static LRESULT CALLBACK frame_proc"},
	} {
		src, err := os.ReadFile(filepath.Join("..", fn.file))
		if err != nil {
			t.Fatal(err)
		}
		body := regexp.MustCompile(`(?ms)^` + regexp.QuoteMeta(fn.name) + `\([^;{]*\{.*?^\}`).FindString(strings.ReplaceAll(string(src), "\r\n", "\n"))
		if body == "" {
			t.Fatalf("%s not found in %s", fn.name, fn.file)
		}
		unit += body + "\n"
	}
	unit += "#include \"popup_frame_withhold_harness.h\"\n"
	dir := t.TempDir()
	file, bin := filepath.Join(dir, "frame.c"), filepath.Join(dir, "frame.exe")
	if err := os.WriteFile(file, []byte(unit), 0o600); err != nil {
		t.Fatal(err)
	}
	cef, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(cc, "-std=gnu11", "-Wall", "-Werror", "-I", cef, "-I", filepath.Join(cef, "nativegate", "testdata"),
		"-o", bin, file, "-luser32").CombinedOutput(); err != nil {
		t.Fatalf("compile: %v\n%s", err, out)
	}
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("popup frame: %v\n%s", err, out)
	}
}
