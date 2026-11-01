package main

// toolface_flags_test.go — W-native; no quarry provenance. validateToolFaceFlags
// is the one place a face selection is refused before anything binds, and this
// file covers the refusals that are rules rather than parsing: ruling 59's
// explicit rejection of --dump-transcript beside --tool-face, and the two
// neighbouring rules it must not disturb.
//
// Ruling 59, verbatim: "--dump-transcript with --tool-face is rejected
// explicitly in validateToolFaceFlags (option a) with a one-line cause naming
// both flags. An accepted flag that does nothing is an unobserved state."

import (
	"strings"
	"testing"
)

// TestDumpTranscriptRejectsToolFace is ruling 59. The dump path prints one
// transcript and exits without opening a Palace store, so a face asked for
// beside it would parse, validate and then bind nothing — which is what the
// combination did before this ruling.
func TestDumpTranscriptRejectsToolFace(t *testing.T) {
	err := validateToolFaceFlags(cliFlags{dumpTranscript: true, toolFace: "127.0.0.1:0", toolFaceRole: "agent:prime:main"})
	if err == nil {
		t.Fatal("--dump-transcript with --tool-face validated; ruling 59 requires an explicit refusal")
	}
	cause := err.Error()
	for _, flag := range []string{"--tool-face", "--dump-transcript"} {
		if !strings.Contains(cause, flag) {
			t.Errorf("cause %q does not name %s; the operator must not have to guess which flag was ignored", cause, flag)
		}
	}
	if strings.Contains(cause, "\n") {
		t.Errorf("cause is more than one line: %q", cause)
	}

	// The refusal is about the COMBINATION, not about either flag. Each alone
	// still validates, so the ruling narrows nothing else.
	if err := validateToolFaceFlags(cliFlags{dumpTranscript: true}); err != nil {
		t.Errorf("--dump-transcript alone = %v, want accepted", err)
	}
	if err := validateToolFaceFlags(cliFlags{toolFace: "127.0.0.1:0", toolFaceRole: "agent:prime:main"}); err != nil {
		t.Errorf("--tool-face alone = %v, want accepted", err)
	}
}

// TestToolFaceFlagRefusalsStandUnchanged is the paired control on the two
// refusals that already lived in this function, so ruling 59's insertion is
// proven not to have reordered them: an unregistered family name is rejected
// with the valid set, and the face's companion flags require the face itself.
func TestToolFaceFlagRefusalsStandUnchanged(t *testing.T) {
	err := validateToolFaceFlags(cliFlags{toolFace: "127.0.0.1:0", toolFaceRole: "agent:prime:main", toolFaceFamilies: "palace_nonesuch"})
	if err == nil || !strings.Contains(err.Error(), "palace_nonesuch") {
		t.Fatalf("unknown family = %v, want a refusal naming the value and the valid set", err)
	}
	err = validateToolFaceFlags(cliFlags{toolFaceFamilies: "palace_memory"})
	if err == nil || !strings.Contains(err.Error(), "--tool-face") {
		t.Fatalf("--tool-face-families without --tool-face = %v, want a refusal naming the required flag", err)
	}
	// Interface selection belongs to the operator. Syntax errors still fail
	// before any listener can be opened.
	if err := validateToolFaceFlags(cliFlags{toolFace: "not-a-host-port", toolFaceRole: "agent:prime:main"}); err == nil {
		t.Fatal("a malformed face address validated; it must be refused before anything binds")
	}
	if err := validateToolFaceFlags(cliFlags{toolFace: "0.0.0.0:9999", toolFaceRole: "agent:prime:main"}); err == nil {
		t.Fatal("a non-loopback face address validated without --tool-face-allow-remote")
	}
	if err := validateToolFaceFlags(cliFlags{toolFace: "0.0.0.0:9999", toolFaceRole: "agent:prime:main", toolFaceRemote: true}); err != nil {
		t.Fatalf("operator-selected interface was refused with --tool-face-allow-remote: %v", err)
	}
	if err := validateToolFaceFlags(cliFlags{toolFace: "127.0.0.1:0"}); err == nil {
		t.Fatal("--tool-face without --tool-face-role validated; the face has no default role")
	}
}
