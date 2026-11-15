//go:build darwin

package singleinstance

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func quietMacLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
}

// This subprocess exercises the production file lock, Unix socket, activation
// queue and acknowledgement. The parent observes its output as the far side.
func TestDarwinOwnerProcessHelper(t *testing.T) {
	if os.Getenv("GORMLIN_SINGLEINSTANCE_HELPER") != "1" {
		return
	}
	holder, err := Acquire(os.Getenv("GORMLIN_SINGLEINSTANCE_ROOT"), quietMacLogger())
	if err != nil || !holder.Primary() {
		fmt.Printf("ERROR acquire %v role=%v\n", err, holder.Role())
		t.FailNow()
	}
	defer holder.Close()
	fmt.Println("READY")
	select {
	case payload := <-holder.Activations():
		fmt.Printf("DELIVERED %s\n", payload)
	case <-time.After(15 * time.Second):
		t.Fatal("helper timed out waiting for activation")
	}
}

func TestDarwinSecondaryProcessForwardsAndGetsRealAcknowledgement(t *testing.T) {
	root := filepath.Join(t.TempDir(), "root")
	cmd := exec.Command(os.Args[0], "-test.run=^TestDarwinOwnerProcessHelper$")
	cmd.Env = append(os.Environ(), "GORMLIN_SINGLEINSTANCE_HELPER=1", "GORMLIN_SINGLEINSTANCE_ROOT="+root)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	}()
	lines := make(chan string, 4)
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
	}()
	select {
	case line := <-lines:
		if line != "READY" {
			t.Fatalf("primary subprocess did not claim the root: %q", line)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("primary subprocess did not become ready")
	}
	secondary, err := Acquire(root, quietMacLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer secondary.Close()
	if secondary.Role() != RoleSecondary {
		t.Fatalf("second process reported role %q", secondary.Role())
	}
	const payload = "gormlin://alert/open?event_id=event%3Aone"
	if err = Forward(root, payload, 2*time.Second, quietMacLogger()); err != nil {
		t.Fatalf("forward was not acknowledged: %v", err)
	}
	select {
	case line := <-lines:
		if line != "DELIVERED "+payload {
			t.Fatalf("primary observed %q, want exact payload", line)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("acknowledged activation did not reach primary queue consumer")
	}
	if err = cmd.Wait(); err != nil {
		t.Fatalf("primary subprocess did not close cleanly: %v", err)
	}
}

func TestDarwinFilesystemAliasesUseOneRootIdentity(t *testing.T) {
	root := filepath.Join(t.TempDir(), "root")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	alias := root + "-alias"
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	first, err := Acquire(root, quietMacLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if got := NamesFor(root); got != first.Names() || RootKey(root) != first.Names().Key {
		t.Fatalf("public names disagree with active Darwin owner: NamesFor=%+v RootKey=%q owner=%+v",
			got, RootKey(root), first.Names())
	}
	second, err := Acquire(alias, quietMacLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if !first.Primary() || second.Role() != RoleSecondary || first.Names().Key != second.Names().Key {
		t.Fatalf("filesystem alias did not share owner identity: first=%+v second=%+v", first.Receipt(), second.Receipt())
	}
	other, err := Acquire(filepath.Join(t.TempDir(), "other-root"), quietMacLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if !other.Primary() || other.Names().Key == first.Names().Key || other.Names().Pipe == first.Names().Pipe {
		t.Fatalf("distinct directory shared active owner identity: first=%+v other=%+v", first.Receipt(), other.Receipt())
	}
	unownedRoot := filepath.Join(t.TempDir(), "unowned")
	if err = Forward(unownedRoot, "gormlin://alert/open?event_id=x", time.Second, quietMacLogger()); !errors.Is(err, ErrNoPrimary) {
		t.Fatalf("forward to unowned root = %v, want ErrNoPrimary", err)
	}
	if _, err = os.Stat(unownedRoot); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("forward created absent profile-adoption target %q: stat err=%v", unownedRoot, err)
	}
	if got := NamesFor(unownedRoot); got.Key == "" || RootKey(unownedRoot) != got.Key {
		t.Fatalf("absent root has no stable pre-publication identity: names=%+v key=%q", got, RootKey(unownedRoot))
	}
}

func TestDarwinCloseInterruptsActivePeerBeforeJoining(t *testing.T) {
	holder, err := Acquire(filepath.Join(t.TempDir(), "root"), quietMacLogger())
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("unix", holder.Names().Pipe)
	if err != nil {
		_ = holder.Close()
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err = bufio.NewReader(conn).ReadString('\n'); err != nil {
		_ = holder.Close()
		t.Fatalf("primary did not accept peer before close: %v", err)
	}
	closed := make(chan error, 1)
	go func() { closed <- holder.Close() }()
	select {
	case err = <-closed:
		if err != nil {
			t.Fatalf("close failed: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close waited for the active peer read deadline instead of closing its connection")
	}
}
