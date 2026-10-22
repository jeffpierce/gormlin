package alerts

import (
	"net/url"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func holdEvent() seam.AlertEvent {
	return seam.AlertEvent{
		ID: "hold:hold-7f3a", HoldID: "hold-7f3a", HoldGeneration: 1,
		EventKind: seam.AlertTaskHolding, Source: "ledger",
		RunID: "run-91", TaskID: "task-4", AttemptID: "attempt-12",
		Reason: "operator_wait", ObservedAt: "2026-09-21T16:06:07Z",
	}
}

func parsedIdentity(t *testing.T, event seam.AlertEvent) url.Values {
	t.Helper()
	argument := ToastLaunchArgument(event)
	if !strings.HasPrefix(argument, ActivationPrefix) {
		t.Fatalf("activation identity is not addressed to the registered protocol: %q", argument)
	}
	values, err := url.ParseQuery(strings.TrimPrefix(argument, ActivationPrefix))
	if err != nil {
		t.Fatalf("activation identity does not parse: %v", err)
	}
	return values
}

// alerts-ceilings.v1.md: opening a hold event selects the exact creation
// generation; a settled or replaced hold must not be silently substituted.
func TestToastLaunchArgumentCarriesExactHoldGeneration(t *testing.T) {
	values := parsedIdentity(t, holdEvent())
	for field, want := range map[string]string{
		"event_id": "hold:hold-7f3a", "event_kind": "dag:task_holding",
		"hold_id": "hold-7f3a", "hold_generation": "1",
		"run_id": "run-91", "task_id": "task-4", "attempt_id": "attempt-12",
	} {
		if got := values.Get(field); got != want {
			t.Fatalf("%s = %q, want %q", field, got, want)
		}
	}
}

func TestToastLaunchArgumentOmitsAbsentCoordinates(t *testing.T) {
	ceiling := seam.AlertEvent{ID: "policy:decision-5", EventKind: seam.AlertCeilingReached, Source: "ledger"}
	values := parsedIdentity(t, ceiling)
	for _, field := range []string{"hold_id", "hold_generation", "run_id", "task_id", "attempt_id"} {
		if _, present := values[field]; present {
			t.Fatalf("%s is present on an event that has no such coordinate", field)
		}
	}
	if values.Get("event_id") != "policy:decision-5" {
		t.Fatalf("event_id = %q", values.Get("event_id"))
	}
}

func TestToastLaunchArgumentKeepsIdentityWhenBounded(t *testing.T) {
	long := holdEvent()
	long.RunID = strings.Repeat("r", maxToastLaunchBytes)
	argument := ToastLaunchArgument(long)
	if len(argument) > maxToastLaunchBytes {
		t.Fatalf("activation identity is %d bytes, over the %d bound", len(argument), maxToastLaunchBytes)
	}
	values := parsedIdentity(t, long)
	if values.Get("event_id") == "" || values.Get("hold_generation") != "1" {
		t.Fatal("identity fields were dropped ahead of navigational coordinates")
	}
	if strings.Contains(argument, strings.Repeat("r", 32)) {
		t.Fatal("an oversized coordinate was truncated into the identity instead of dropped")
	}
}

func TestToastTagIsBoundedAndDistinct(t *testing.T) {
	first, second := ToastTag("hold:hold-7f3a"), ToastTag("hold:hold-7f3b")
	if first == second {
		t.Fatal("two events share one OS notification tag and would replace each other")
	}
	for _, tag := range []string{first, second, ToastTag(strings.Repeat("x", 4096))} {
		if tag == "" || len(tag) > 64 {
			t.Fatalf("tag %q violates the 64-character platform bound", tag)
		}
	}
	if len(ToastGroup) == 0 || len(ToastGroup) > 64 {
		t.Fatalf("group %q violates the 64-character platform bound", ToastGroup)
	}
}
