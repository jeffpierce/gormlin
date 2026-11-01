// W-native; no quarry provenance.
// reference only: gormlin-app internal/mcp/server/http.go @
// db473fe6225d9a91db429be4e9971df576db17d7 had no rebind path and no readable
// state, so there was nothing here to port.
//
// These rows are the lifecycle obligations palace-tool-face.v1.md states: a
// malformed address refused at configuration time, an enabled face reporting
// the address it actually bound, a live edit rebinding with both addresses
// reported and the old listener stopped, a failed rebind leaving the previous
// listener serving, and an unconfigured face that is off without being a
// failure.
package toolface

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools/palacememory"
)

func witnessRuntimeConfig(listen string) RuntimeConfig {
	return RuntimeConfig{
		Face: seam.FaceConfig{
			ID:       "runtime",
			Enabled:  true,
			Label:    "runtime-face",
			Listen:   listen,
			Families: []string{palacememory.FamilyName},
			Role:     testRole,
		},
		ConfigRevision:     41,
		Source:             "test",
		ReadPermissionTier: fullPermissionTierReader(), RoleTools: testRoleTools,
		Deps:    FamilyDeps{Memory: &recordingMemory{}},
		Name:    "gormlin-palace",
		Version: "test",
	}
}

func TestRuntime_UnconfiguredFaceIsOffAndNotAFailure(t *testing.T) {
	runtime, err := Start(RuntimeConfig{})
	if err != nil {
		t.Fatalf("an unconfigured face must not be an error: %v", err)
	}
	defer runtime.Close()
	state := runtime.State()
	if state.Configured || state.Serving {
		t.Errorf("unconfigured face reports %+v", state)
	}
	if word := state.FaceStateWord(); word != "unconfigured" {
		t.Errorf("state word = %q, want unconfigured", word)
	}
}

func TestRuntime_MalformedAddressRefused(t *testing.T) {
	runtime, err := Start(witnessRuntimeConfig("not-a-host-port"))
	if err == nil {
		runtime.Close()
		t.Fatal("a malformed listen address must be refused, not bound")
	}
	state := runtime.State()
	if state.Serving || state.Address != "" {
		t.Errorf("a refused face must report no address: %+v", state)
	}
	if state.Cause == "" || state.FaceStateWord() != "failed" {
		t.Errorf("a refused face must report its cause: %+v", state)
	}
}

func TestRuntime_BindsLoopbackAndReportsTheEffectiveAddress(t *testing.T) {
	runtime, err := Start(witnessRuntimeConfig(seam.DefaultFaceListen))
	if err != nil {
		t.Fatalf("bring-up: %v", err)
	}
	defer runtime.Close()

	state := runtime.State()
	if !state.Serving || state.Address == "" || strings.HasSuffix(state.Address, ":0") {
		t.Fatalf("an enabled face must report the port it actually got: %+v", state)
	}
	if len(state.Families) != 1 || state.Families[0] != palacememory.FamilyName {
		t.Errorf("mounted families = %v, want exactly the configured one", state.Families)
	}
	if state.ConfigRevision != 41 || state.Source != "test" {
		t.Errorf("state lost its provenance: %+v", state)
	}
	resp := dialTools(t, state.Address)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the reported address does not serve: status %d", resp.StatusCode)
	}
}

func TestRuntime_RebindReportsBothAddressesAndStopsTheOldListener(t *testing.T) {
	runtime, err := Start(witnessRuntimeConfig(seam.DefaultFaceListen))
	if err != nil {
		t.Fatalf("bring-up: %v", err)
	}
	defer runtime.Close()
	first := runtime.State().Address
	before := dialTools(t, first)
	before.Body.Close()
	if before.StatusCode != http.StatusOK {
		t.Fatalf("original address did not serve before rebind: old=%s status=%d", first, before.StatusCode)
	}

	next := runtime.State()
	face := seam.FaceConfig{ID: "runtime", Enabled: true, Label: "runtime-face", Listen: seam.DefaultFaceListen, Families: next.Families, Role: testRole}
	if err := runtime.Rebind(face, 42, "live-edit"); err != nil {
		t.Fatalf("rebind: %v", err)
	}
	state := runtime.State()
	if state.Address == "" || state.Address == first {
		t.Fatalf("rebind did not bind a new address: %+v", state)
	}
	if state.PreviousAddress != first {
		t.Errorf("rebind did not report the previous address: %+v", state)
	}
	if state.ConfigRevision != 42 || state.Source != "live-edit" {
		t.Errorf("rebind did not carry the new revision: %+v", state)
	}

	// The old HTTP address must stop responding after the live rebind.
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	oldResp, oldErr := client.Get("http://" + first + "/")
	if oldErr == nil {
		oldResp.Body.Close()
		t.Fatalf("old HTTP listener still responded after rebind: old=%s status=%d new=%s", first, oldResp.StatusCode, state.Address)
	}

	resp := dialTools(t, state.Address)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the rebound address does not serve: status %d", resp.StatusCode)
	}
}

func TestRuntime_FailedRebindLeavesThePreviousListenerServing(t *testing.T) {
	runtime, err := Start(witnessRuntimeConfig(seam.DefaultFaceListen))
	if err != nil {
		t.Fatalf("bring-up: %v", err)
	}
	defer runtime.Close()
	serving := runtime.State().Address

	// A refused address never costs the operator the face they already had, and
	// the failure is reported rather than a new address being claimed.
	refused := seam.FaceConfig{ID: "runtime", Enabled: true, Label: "runtime-face", Listen: "not-a-host-port", Families: runtime.State().Families, Role: testRole}
	if err := runtime.Rebind(refused, 43, "live-edit"); err == nil {
		t.Fatal("a malformed rebind must fail")
	}
	state := runtime.State()
	if !state.Serving || state.Address != serving {
		t.Fatalf("a failed rebind must leave the previous listener serving: %+v", state)
	}
	resp := dialTools(t, serving)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("previous listener stopped serving after a failed rebind: status %d", resp.StatusCode)
	}
}

func TestRuntime_ConfiguredFamilyWithNoServiceIsReportedUnavailable(t *testing.T) {
	cfg := witnessRuntimeConfig(seam.DefaultFaceListen)
	cfg.Face.Families = []string{palacememory.FamilyName, "palace_recall"}
	runtime, err := Start(cfg)
	if err != nil {
		t.Fatalf("bring-up: %v", err)
	}
	defer runtime.Close()
	state := runtime.State()
	if len(state.Unavailable) != 1 || state.Unavailable[0] != "palace_recall" {
		t.Fatalf("a family with no backing service must be reported, not silently dropped: %+v", state)
	}
	if len(state.Families) != 1 || state.Families[0] != palacememory.FamilyName {
		t.Errorf("mounted set = %v, want only the available family", state.Families)
	}
}
