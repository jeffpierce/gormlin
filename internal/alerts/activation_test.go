package alerts

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The launch URI and the parser are one wire contract across two processes: the
// toast is written by the running host and read by a different gormlin.exe that
// Windows launched for the click. A drift between them sends the operator to the
// wrong event or to nothing, so the round trip is pinned here.
func TestActivationRoundTripPreservesExactIdentity(t *testing.T) {
	event := holdEvent()
	parsed, err := ParseActivation(ToastLaunchArgument(event))
	if err != nil {
		t.Fatalf("the host cannot parse its own activation URI: %v", err)
	}
	if parsed.EventID != event.ID || parsed.EventKind != event.EventKind {
		t.Fatalf("event identity = %q/%q, want %q/%q", parsed.EventID, parsed.EventKind, event.ID, event.EventKind)
	}
	if parsed.HoldID != event.HoldID || parsed.HoldGeneration != event.HoldGeneration || !parsed.HoldGenerationSet {
		t.Fatalf("hold identity = %q gen %d set %v, want %q gen %d set true",
			parsed.HoldID, parsed.HoldGeneration, parsed.HoldGenerationSet, event.HoldID, event.HoldGeneration)
	}
	if parsed.RunID != event.RunID || parsed.TaskID != event.TaskID || parsed.AttemptID != event.AttemptID {
		t.Fatalf("navigational coordinates = %q/%q/%q", parsed.RunID, parsed.TaskID, parsed.AttemptID)
	}
}

// A ceiling event carries no hold, and the absence must survive the round trip:
// HoldGenerationSet false is what keeps the resolver from comparing generation 0
// against a live hold and calling it replaced.
func TestActivationWithoutHoldReportsNoGeneration(t *testing.T) {
	ceiling := seam.AlertEvent{ID: "policy:decision-5", EventKind: seam.AlertCeilingReached, Source: "ledger"}
	parsed, err := ParseActivation(ToastLaunchArgument(ceiling))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.HoldID != "" || parsed.HoldGenerationSet {
		t.Fatalf("a ceiling activation claims hold %q generation-set %v", parsed.HoldID, parsed.HoldGenerationSet)
	}
}

func TestParseActivationRefusesWhatItCannotResolve(t *testing.T) {
	cases := map[string]string{
		"other scheme":      "https://alert/open?event_id=hold:1",
		"other authority":   "gormlin://browser/open?event_id=hold:1",
		"other path":        "gormlin://alert/dismiss?event_id=hold:1",
		"no event id":       "gormlin://alert/open?event_kind=dag:task_holding",
		"unparsed genation": "gormlin://alert/open?event_id=hold:1&hold_generation=later",
	}
	for name, uri := range cases {
		if _, err := ParseActivation(uri); err == nil {
			t.Fatalf("%s: %q was accepted; a guessed target opens the wrong event", name, uri)
		}
	}
}

func TestIsActivationURIRecognisesOnlyThisProtocol(t *testing.T) {
	for _, arg := range []string{"gormlin://alert/open?event_id=x", "GORMLIN://alert/open?event_id=x", " gormlin:whatever"} {
		if !IsActivationURI(arg) {
			t.Fatalf("argv scan missed %q; the click would open a second window", arg)
		}
	}
	for _, arg := range []string{"--data-root", `C:\Users\x\.gormlin`, "gormlin-alert:?event_id=x", ""} {
		if IsActivationURI(arg) {
			t.Fatalf("argv scan claimed %q is an activation", arg)
		}
	}
}

func TestParseActivationRejectsAnOversizedURI(t *testing.T) {
	long := ActivationPrefix + "event_id=" + strings.Repeat("x", maxToastLaunchBytes)
	if _, err := ParseActivation(long); err == nil {
		t.Fatal("an unbounded activation URI was accepted from the command line")
	}
}
