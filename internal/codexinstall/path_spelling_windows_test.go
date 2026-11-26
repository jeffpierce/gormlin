//go:build windows

package codexinstall

// One Windows file has two legal spellings: its long name and its 8.3 short
// name. A CI machine whose TEMP is the short form (C:\Users\RUNNER~1\...) makes
// t.TempDir() hand a test a short spelling, the discovery path keeps whatever
// spelling the environment variable had, and filepath.EvalSymlinks returns the
// long one. Comparing those two strings reports "not resolved" for a file that
// is present and was found (ci.yml run 45764337095, service_test.go:110).

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// sameExecutablePath reports whether two absolute paths name the same file: each
// is put in its long spelling and the two are compared case-insensitively, as
// this filesystem compares them. GetLongPathName expands the spelling only and
// follows no reparse point, so a discovery that named a different file still
// fails this comparison.
func sameExecutablePath(left, right string) bool {
	return strings.EqualFold(longSpelling(left), longSpelling(right))
}

// longSpelling returns path's long spelling, or path cleaned when the volume or
// the file cannot answer (a missing file keeps the strict comparison).
func longSpelling(path string) string {
	cleaned := filepath.Clean(path)
	in, err := windows.UTF16PtrFromString(cleaned)
	if err != nil {
		return cleaned
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetLongPathName(in, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || n >= uint32(len(buf)) {
		return cleaned
	}
	return windows.UTF16ToString(buf[:n])
}

// shortSpelling returns path's 8.3 short spelling, and false when this volume
// does not produce one, so a test can skip instead of asserting nothing.
func shortSpelling(path string) (string, bool) {
	in, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", false
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetShortPathName(in, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || n >= uint32(len(buf)) {
		return "", false
	}
	return windows.UTF16ToString(buf[:n]), true
}

// TestSameExecutablePathExpandsShortSpelling manufactures the spelling difference
// a short TEMP produces: the raw comparison the discovery test used to make
// reads these two paths as different files, and sameExecutablePath reads them as
// one.
func TestSameExecutablePathExpandsShortSpelling(t *testing.T) {
	dir := t.TempDir()
	executable := filepath.Join(dir, "codex.exe")
	if err := os.WriteFile(executable, []byte("controlled local executable"), 0o600); err != nil {
		t.Fatal(err)
	}
	short, ok := shortSpelling(dir)
	if !ok || strings.EqualFold(short, dir) {
		t.Skip("this volume has 8.3 short names disabled, so no short spelling can be manufactured")
	}
	shortExecutable := filepath.Join(short, "codex.exe")
	if shortExecutable == executable {
		t.Fatalf("short spelling did not differ: short=%q long=%q", shortExecutable, executable)
	}
	if !sameExecutablePath(shortExecutable, executable) {
		t.Fatalf("short spelling was not compared as the same file: short=%q long=%q",
			shortExecutable, executable)
	}
}
