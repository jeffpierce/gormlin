//go:build linux

package hostprocess

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCurrentLinuxIncarnationIsAlive(t *testing.T) {
	id, err := Current(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if id.MachineID == "" || id.PID == 0 || !validToken(id.CreationToken) {
		t.Fatalf("incomplete Linux process identity: %+v", id)
	}
	if got := Observe(context.Background(), id); got.State != "alive" || got.Reason != "process_running" {
		t.Fatalf("current process observation = %+v", got)
	}
}

func TestLinuxIncarnationMismatchAndMissingIdentity(t *testing.T) {
	id, err := Current(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	boot, ticks, ok := parseCreationToken(id.CreationToken)
	if !ok {
		t.Fatalf("current token is invalid: %q", id.CreationToken)
	}
	id.CreationToken = fmt.Sprintf("%s:%d", boot, ticks+1)
	if got := Observe(context.Background(), id); got.State != "dead" || got.Reason != "creation_token_changed" {
		t.Fatalf("reused process identity = %+v", got)
	}
	if got := Observe(context.Background(), seam.HostProcessIdentity{}); got.State != "unavailable" || got.Reason != "identity_missing" {
		t.Fatalf("missing identity = %+v", got)
	}
}

func TestLinuxProcStatUsesLastCommandDelimiter(t *testing.T) {
	fields := append([]string{"S"}, make([]string, 18)...)
	for i := 1; i < len(fields); i++ {
		fields[i] = "1"
	}
	fields = append(fields, "987654")
	stat := fmt.Sprintf("77 (comm has ) and ( spaces)) %s", strings.Join(fields, " "))
	ticks, err := parseStartTicks(stat, 77)
	if err != nil || ticks != 987654 {
		t.Fatalf("parsed starttime = %d, %v", ticks, err)
	}
}

func validToken(token string) bool {
	_, _, ok := parseCreationToken(token)
	return ok
}
