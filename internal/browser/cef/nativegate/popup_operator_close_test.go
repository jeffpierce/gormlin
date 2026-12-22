package nativegate

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// The operator closing a popup's window is a fact the native close request
// records; Stay, a refused close and a host's own close do not carry it. The
// real functions run against a stand-in for the CEF close.
func TestPopupOperatorCloseIsCarriedFromTheRequest(t *testing.T) {
	cc, err := exec.LookPath("cc")
	if err != nil {
		cc, err = exec.LookPath("gcc")
	}
	if err != nil {
		if runtime.GOOS == "windows" {
			t.Skip("no C compiler on PATH on this Windows runner; the functions are plain C and run on Linux and macOS")
		}
		t.Fatalf("no C compiler: %v", err)
	}
	unit := "#include \"popup_operator_close_prelude.h\"\n"
	for _, fn := range []struct{ file, name string }{
		{"shim_lifecycle.c", "int shim_lifecycle_operator_closing"},
		{"shim_lifecycle.c", "void shim_lifecycle_declined"},
		{"shim_popup.c", "static void close_popup"},
		{"shim_popup.c", "int shim_popup_capture_lost"},
		{"shim_popup.c", "int shim_popup_frame_close_requested"},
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
	unit += "#include \"popup_operator_close_harness.h\"\n"
	dir := t.TempDir()
	file, bin := filepath.Join(dir, "popup.c"), filepath.Join(dir, "popup.exe")
	if err := os.WriteFile(file, []byte(unit), 0o600); err != nil {
		t.Fatal(err)
	}
	testdata, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(cc, "-std=c11", "-Wall", "-Werror", "-I", testdata, "-o", bin, file).CombinedOutput(); err != nil {
		t.Fatalf("compile: %v\n%s", err, out)
	}
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("popup close: %v\n%s", err, out)
	}
}
