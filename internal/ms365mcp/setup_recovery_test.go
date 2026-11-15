package ms365mcp

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// No process launcher is constructed: this exercises the production argv plan
// against inert files under an isolated temporary directory.
func TestSetupRecoveryWindowsNPM(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Node tools & spaces")
	cli := filepath.Join(dir, "node_modules", "npm", "bin", "npm-cli.js")
	if err := os.MkdirAll(filepath.Dir(cli), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cli, []byte("throw Error('must never execute')"), 0600); err != nil {
		t.Fatal(err)
	}
	tc := toolchain{node: filepath.Join(dir, "node.exe"), npm: filepath.Join(dir, "npm.cmd")}
	args := []string{"ci", "--engine-strict", "--ignore-scripts"}
	for _, suffix := range []string{"npm.cmd", "npm.CMD", "npm.bat"} {
		tc.npm = filepath.Join(dir, suffix)
		exe, got, err := npmLaunch(tc, "windows", args)
		if err != nil || exe != tc.node || !reflect.DeepEqual(got, append([]string{cli}, args...)) {
			t.Fatalf("launch %s: %q %q %v", suffix, exe, got, err)
		}
	}
	for _, platform := range []string{"linux", "darwin"} {
		exe, got, err := npmLaunch(tc, platform, args)
		if err != nil || exe != tc.npm || !reflect.DeepEqual(got, args) {
			t.Fatalf("native launch: %q %q %v", exe, got, err)
		}
	}
	tc.npm = filepath.Join(dir, "npm.exe")
	if exe, _, err := npmLaunch(tc, "windows", args); err != nil || exe != tc.npm {
		t.Fatalf("executable npm: %q %v", exe, err)
	}
	tc.npm = filepath.Join(dir, "missing", "npm.cmd")
	if _, _, err := npmLaunch(tc, "windows", args); err == nil {
		t.Fatal("missing npm CLI accepted")
	}
}

// Publication is exercised directly, so no sign-in, process, credentials or
// profile exists. Delayed old success/failure must not touch the replacement.
func TestSetupRecoverySignInOwnership(t *testing.T) {
	for _, res := range []childResult{{stdout: `{"success":true,"userData":{"userPrincipalName":"old"}}`}, {exit: 1, stderr: "old failure"}} {
		old, cancelOld := context.WithCancel(context.Background())
		cancelOld()
		replacement, cancelNew := context.WithCancel(context.Background())
		m := &Manager{log: slog.New(slog.NewTextHandler(io.Discard, nil)), signInID: 2, cancelIn: cancelNew, state: "signing_in"}
		m.publishSignIn(old, 1, "old", res)
		if m.cancelIn == nil || m.state != "signing_in" || m.account != "" || m.cause != "" {
			t.Fatalf("old completion clobbered replacement: %+v", m)
		}
		m.cancelIn()
		if replacement.Err() == nil {
			t.Fatal("replacement cancellation handle lost")
		}
		m.publishSignIn(replacement, 2, "new", res)
		if m.cancelIn != nil || m.state != "signed_out" || m.account != "" {
			t.Fatal("cancelled current completion published success")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := &Manager{log: slog.New(slog.NewTextHandler(io.Discard, nil)), signInID: 3, cancelIn: cancel, state: "signing_in"}
	m.publishSignIn(ctx, 3, "current", childResult{stdout: `{"success":true,"userData":{"userPrincipalName":"current"}}`})
	if m.state != "signed_in" || m.account != "current" || m.cancelIn != nil {
		t.Fatal("current completion did not publish")
	}
	m.publishSignIn(ctx, 3, "duplicate", childResult{exit: 1})
	if m.state != "signed_in" {
		t.Fatal("duplicate completion overwrote settled state")
	}
}
