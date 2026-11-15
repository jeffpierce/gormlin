package appserver

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func TestAppServerScriptLaunchPreservesSelectedIdentity(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "codex.js")
	name := "node"
	if runtime.GOOS == "windows" {
		name = "node.exe"
	}
	node := filepath.Join(root, name)
	if err := os.WriteFile(node, []byte("fixture, never launched"), 0700); err != nil {
		t.Fatal(err)
	}
	opts, err := resolveLaunchOptions(Options{Binary: script, Env: []string{"PATH=" + root}})
	if err != nil || opts.Binary != script || opts.CommandBinary != node || !reflect.DeepEqual(launchArgs(opts), []string{script, "app-server"}) {
		t.Fatal("app-server launch lost source identity or script argument")
	}
}
