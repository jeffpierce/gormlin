package launchspec

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func TestScriptLaunchPreservesPayloadAndArguments(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "node_modules", "@openai", "codex", "bin", "codex.js")
	if err := os.MkdirAll(filepath.Dir(script), 0700); err != nil {
		t.Fatal(err)
	}
	nodeName := "node"
	if runtime.GOOS == "windows" {
		nodeName = "node.exe"
	}
	node := filepath.Join(root, nodeName)
	for _, path := range []string{script, node} {
		if err := os.WriteFile(path, []byte("fixture, never executed"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	binary, prefix, err := Resolve(script, []string{"PATH=" + t.TempDir()})
	if err != nil || binary != node || !reflect.DeepEqual(Args(prefix, "app-server"), []string{script, "app-server"}) {
		t.Fatal("script payload was not preserved as an exact argument")
	}
	if !reflect.DeepEqual(Args(prefix, "--version"), []string{script, "--version"}) {
		t.Fatal("version target differed from app-server")
	}
	if err := os.Remove(node); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Resolve(script, []string{"PATH=" + t.TempDir()}); err == nil {
		t.Fatal("missing interpreter accepted")
	}
}
