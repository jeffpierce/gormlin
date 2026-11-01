//go:build windows

package hostprocess

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCurrentProcessObservation(t *testing.T) {
	id, err := Current(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if id.MachineID == "" || id.PID == 0 || id.CreationToken == "" {
		t.Fatalf("incomplete process identity: %+v", id)
	}
	observation := Observe(context.Background(), id)
	if observation.State != "alive" || observation.Reason != "process_running" {
		t.Fatalf("current process observation: %+v", observation)
	}
}

func TestAbsentProcessObservationIsDead(t *testing.T) {
	id, err := Current(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	id.PID = ^uint32(0)
	observation := Observe(context.Background(), id)
	if observation.State != "dead" || observation.Reason != "pid_absent" {
		t.Fatalf("absent process observation: %+v", observation)
	}
}

func TestIncompleteIdentityIsUnavailable(t *testing.T) {
	observation := Observe(context.Background(), seam.HostProcessIdentity{})
	if observation.State != "unavailable" || observation.Reason != "identity_missing" {
		t.Fatalf("incomplete identity observation: %+v", observation)
	}
}
