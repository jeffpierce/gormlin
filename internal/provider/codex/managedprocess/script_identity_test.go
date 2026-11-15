package managedprocess

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestScriptLauncherCapturesInterpreterIdentity(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "codex.js")
	nodeName := "node"
	if runtime.GOOS == "windows" {
		nodeName = "node.exe"
	}
	node := filepath.Join(root, nodeName)
	for _, path := range []string{script, node} {
		if err := os.WriteFile(path, []byte("synthetic fixture"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	options := Options{Binary: script, BaseEnv: []string{"PATH=" + root, "HOME=" + root, "USERPROFILE=" + root}}
	first, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	if first.Executable() != script || first.launchBinary != node || len(first.launchPrefix) != 1 || first.launchPrefix[0] != script {
		t.Fatal("launcher collapsed payload into interpreter identity")
	}
	if err := os.WriteFile(node, []byte("changed synthetic interpreter"), 0700); err != nil {
		t.Fatal(err)
	}
	second, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	if first.Fingerprint() == second.Fingerprint() {
		t.Fatal("interpreter replacement did not change launcher identity")
	}
}
