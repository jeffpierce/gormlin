package standingagent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// An agent names its persona by Palace memory; the host fills in the exact
// captured reference. A full reference and null pass through unchanged.
func TestShortPersonaSourceIsCapturedByTheHost(t *testing.T) {
	digest := strings.Repeat("a", 64)
	var asked []string
	capture := func(_ context.Context, database string, memoryID int64, expected string) (seam.PalaceInstructionRef, error) {
		asked = append(asked, database+"|"+expected)
		return seam.PalaceInstructionRef{Database: database, MemoryID: memoryID, Digest: digest}, nil
	}
	raw := json.RawMessage(`{"persona":{"database":"agents","memory_id":1},"role":null}`)
	out, err := captureShortSources(context.Background(), capture, raw)
	if err != nil {
		t.Fatal(err)
	}
	edit, err := (&definitionInput{StandingAgentID: ptr("agent:prime:main"), ExpectedDefinitionRevision: ptrU(1), DisplayName: ptr("Prime"),
		Enabled: ptrB(true), Instructions: ptr("Be useful."), PalaceSources: out}).edit()
	if err != nil {
		t.Fatalf("captured sources were not accepted by save: %v (%s)", err, out)
	}
	if edit.PalaceSources == nil || edit.PalaceSources.Persona == nil || edit.PalaceSources.Persona.Digest != digest || edit.PalaceSources.Role != nil {
		t.Fatalf("persona was not captured: %+v", edit.PalaceSources)
	}
	if len(asked) != 1 || asked[0] != "agents|" {
		t.Fatalf("capture should be asked once for the current revision: %v", asked)
	}
	full := json.RawMessage(`{"persona":{"database":"agents","memory_id":1,"digest":"` + digest + `"},"role":null}`)
	if same, err := captureShortSources(context.Background(), nil, full); err != nil || string(same) != string(full) {
		t.Fatalf("a full reference must pass through untouched: %s err=%v", same, err)
	}
	if _, err := captureShortSources(context.Background(), nil, raw); err == nil {
		t.Fatal("a short reference without a capture authority must be refused, not saved")
	}
}

func ptr(s string) *string  { return &s }
func ptrU(v uint64) *uint64 { return &v }
func ptrB(v bool) *bool     { return &v }
