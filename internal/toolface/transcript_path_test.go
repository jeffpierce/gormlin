package toolface

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestValidateTranscriptPath(t *testing.T) {
	root := t.TempDir()
	good := filepath.Join(root, "t.jsonl")
	if err := os.WriteFile(good, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "x.jsonl")
	if err := os.WriteFile(other, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateTranscriptPath(good, []string{root}); err != nil {
		t.Fatalf("under root: %v", err)
	}
	for _, bad := range []string{other, "relative/t.jsonl", `\\attacker\share\x`, `//attacker/share/x`, `\\?\C:\x`, `\\.\pipe\x`} {
		if _, err := ValidateTranscriptPath(bad, []string{root}); err == nil || err == os.ErrNotExist {
			t.Fatalf("%q was not refused: %v", bad, err)
		}
	}
	if runtime.GOOS == "windows" {
		if _, err := ValidateTranscriptPath(`\\attacker\share\x`, []string{root}); err == nil {
			t.Fatal("UNC accepted")
		}
	}
	if _, err := ValidateTranscriptPath(filepath.Join(root, "missing.jsonl"), []string{root}); err != os.ErrNotExist {
		t.Fatalf("missing file: %v", err)
	}
}
