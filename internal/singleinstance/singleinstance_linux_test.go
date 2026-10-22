//go:build linux

package singleinstance

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLinuxDataRootClaimAliasesAndForwarding(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "profile")
	alias := filepath.Join(base, "alias")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	primary, err := Acquire(root, log)
	if err != nil {
		t.Fatal(err)
	}
	defer primary.Close()
	if !primary.Primary() {
		t.Fatalf("first claim role = %q", primary.Role())
	}
	secondary, err := Acquire(alias, log)
	if err != nil {
		t.Fatal(err)
	}
	defer secondary.Close()
	if secondary.Role() != RoleSecondary || secondary.Names().Key != primary.Names().Key {
		t.Fatalf("alias claim did not find primary: primary=%+v secondary=%+v", primary.Names(), secondary.Receipt())
	}
	received := make(chan string, 1)
	go func() { received <- <-primary.Activations() }()
	if err := Forward(alias, FocusPayload, time.Second, log); err != nil {
		t.Fatal(err)
	}
	select {
	case payload := <-received:
		if payload != FocusPayload {
			t.Fatalf("forwarded payload = %q", payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("primary did not receive acknowledged activation")
	}
	if err := primary.Close(); err != nil {
		t.Fatalf("close primary: %v", err)
	}
	reopened, err := Acquire(alias, log)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if !reopened.Primary() {
		t.Fatalf("released root was not reacquired: %q", reopened.Role())
	}
	other, err := Acquire(filepath.Join(base, "other-profile"), log)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if !other.Primary() {
		t.Fatalf("independent root role = %q", other.Role())
	}
}
