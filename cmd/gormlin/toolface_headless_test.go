package main

// toolface_headless_test.go — the two things the headless face wiring must keep
// true, both of which were live defects rather than hypotheticals:
//
//  1. a face composed with NO window binds and reports its effective address
//     (docs/claude-code-palace-witness-r77-2026-09-21.md: `--no-window` reached a
//     boot path that never called startToolFace, so `--tool-face` bound nothing);
//  2. a composition with no Palace store reports its families unavailable
//     instead of mounting a typed-nil service — FamilyDeps' fields are
//     interfaces, so a nil *palace.Store assigned to one is a NON-nil interface
//     that mounts as available and panics on the first call.
//
// Both rows exercise the same startToolFace the windowed path calls; there is
// only one. Loopback, ephemeral port, closed at the end of the row.

import (
	"net/http"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func headlessFaceFlags() cliFlags {
	return cliFlags{
		noWindow:         true,
		toolFace:         "127.0.0.1:0",
		toolFaceFamilies: "palace_memory",
		toolFaceLabel:    "headless-witness",
		toolFaceHook:     true,
		toolFaceRole:     "agent:prime:main",
	}
}

func TestStartToolFaceBindsWithNoWindowAndNoStore(t *testing.T) {
	flags := headlessFaceFlags()
	if err := validateToolFaceFlags(flags); err != nil {
		t.Fatalf("the headless witness flag set must validate: %v", err)
	}
	face := startToolFace(faceComposition{flags: flags, revision: 7, dataRoot: t.TempDir()}, nil)
	if face == nil {
		t.Fatal("--tool-face with no window produced no face at all (the r77 gap)")
	}
	defer face.Close()

	states := face.States()
	if len(states) != 1 {
		t.Fatalf("--tool-face describes exactly one face, got %+v", states)
	}
	state := states[0]
	if state.ID != "headless-witness" || state.Access.Level("prime") != seam.PalaceAccessRead {
		t.Errorf("a flag face needs an id and the default read access: %+v", state)
	}
	if !state.Serving || state.Address == "" || strings.HasSuffix(state.Address, ":0") {
		t.Fatalf("a windowless face must report the port it actually got: %+v", state)
	}
	if state.Label != "headless-witness" || state.Source != "launch-flag" || state.ConfigRevision != 7 {
		t.Errorf("face lost its provenance: %+v", state)
	}
	// No store: the named family is reported, not mounted from a nil service.
	if len(state.Families) != 0 || len(state.Unavailable) != 1 || state.Unavailable[0] != "palace_memory" {
		t.Fatalf("a face with no Palace store must report the family unavailable: %+v", state)
	}
	// The reported address really accepts, and tools/list over it answers with an
	// empty tool set rather than a panic from a typed-nil service.
	req, err := http.NewRequest(http.MethodPost, "http://"+state.Address+"/",
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("the reported address does not accept: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("tools/list over the headless face = status %d", resp.StatusCode)
	}
}

// An absent --tool-face is the default and constructs no listener and no face, on
// the headless path exactly as on the windowed one.
//
// It is no longer SILENT: ruling 70 requires this boot to say that a later
// enabling edit takes effect at next start, so the path now emits one receipt.
// toolface_next_start_test.go asserts that receipt and the matching note on the
// configuration authority's reply; this test keeps the part that did not change,
// which is that nothing is constructed.
func TestStartToolFaceWithoutTheFlagIsSilent(t *testing.T) {
	if face := startToolFace(faceComposition{flags: cliFlags{noWindow: true}}, nil); face != nil {
		face.Close()
		t.Fatal("a face was constructed without --tool-face")
	}
}

// Closing twice is safe, which is what the headless defer chain and
// --exit-after-seconds both depend on.
func TestStartToolFaceCloseIsIdempotent(t *testing.T) {
	face := startToolFace(faceComposition{flags: headlessFaceFlags(), revision: 1}, nil)
	if face == nil {
		t.Fatal("no face")
	}
	face.Close()
	face.Close()
	if states := face.States(); len(states) != 0 {
		t.Fatalf("a closed face set still reports faces: %+v", states)
	}
}
