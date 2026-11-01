package config

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestBillingSourcesWholeListPatchDetachesAndClears(t *testing.T) {
	sources := []seam.BillingSourceConfig{{
		ID: "openai", Label: "OpenAI", VendorID: "VENDOR-OPENAI", Enabled: true,
		CredentialEnvironment: "OPENAI_BILLING_KEY", ProjectIDs: []string{"project-1"}, APIKeyIDs: []string{"key-1"},
	}}
	base := Defaults()
	updated, err := applyPatch(base, seam.ConfigApplyCommand{Source: "test", Patch: seam.ConfigPatch{BillingSources: &sources}})
	if err != nil || len(updated.BillingSources) != 1 {
		t.Fatalf("billing source patch failed: %+v, %v", updated.BillingSources, err)
	}
	sources[0].ProjectIDs[0] = "mutated"
	if updated.BillingSources[0].ProjectIDs[0] != "project-1" {
		t.Fatal("applied billing source aliases the caller's filter slice")
	}
	cloned := cloneConfig(updated)
	cloned.BillingSources[0].APIKeyIDs[0] = "mutated"
	if updated.BillingSources[0].APIKeyIDs[0] != "key-1" {
		t.Fatal("config clone aliases a billing source filter slice")
	}
	empty := []seam.BillingSourceConfig{}
	cleared, err := applyPatch(updated, seam.ConfigApplyCommand{Source: "test", Patch: seam.ConfigPatch{BillingSources: &empty}})
	if err != nil || cleared.BillingSources == nil || len(cleared.BillingSources) != 0 {
		t.Fatalf("explicit empty list did not clear billing sources: %+v, %v", cleared.BillingSources, err)
	}
}

func TestBillingSourcesDecodeThroughStartupAndWatchedFile(t *testing.T) {
	want := []seam.BillingSourceConfig{{
		ID: "anthropic", Label: "Anthropic", VendorID: "VENDOR-ANTHROPIC", Enabled: false,
		CredentialEnvironment: "ANTHROPIC_BILLING_KEY", WorkspaceIDs: []string{"workspace-1"},
	}}
	raw, err := json.Marshal(map[string]any{"billing_sources": want})
	if err != nil {
		t.Fatal(err)
	}
	decoded := decodeFileConfig(raw)
	if len(decoded.issues) != 0 || len(decoded.inputFields) != 1 || decoded.inputFields[0].Key != "billingSources" {
		t.Fatalf("billing source file field was not recognized: issues=%v fields=%+v", decoded.issues, decoded.inputFields)
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "gormlin.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	seeded, sources, err := SeedWithOptions(Flags{DataRoot: root}, InitialSeedOptions{}, slog.New(slog.DiscardHandler))
	if err != nil || len(seeded.BillingSources) != 1 || seeded.BillingSources[0].WorkspaceIDs[0] != "workspace-1" {
		t.Fatalf("startup did not apply billing sources: %+v, %v", seeded.BillingSources, err)
	}
	from := map[string]string{}
	for _, source := range sources {
		from[source.Field] = source.From
	}
	if from["BillingSources"] != "file" {
		t.Fatalf("startup source for BillingSources = %q, want file", from["BillingSources"])
	}
	input, report, err := ReadBootstrapFileReport(root)
	issues := report.Keys
	if err != nil || len(issues) != 0 {
		t.Fatalf("watched-file reader rejected billing sources: issues=%v err=%v", issues, err)
	}
	updated, skipped, applied, err := applyBootstrapFileInput(Defaults(), &input, false)
	if err != nil || len(skipped) != 0 || len(updated.BillingSources) != 1 ||
		updated.BillingSources[0].WorkspaceIDs[0] != "workspace-1" || applied["BillingSources"] != "file" {
		t.Fatalf("watched-file authority did not apply billing sources: %+v skipped=%v applied=%v err=%v", updated.BillingSources, skipped, applied, err)
	}
}

func TestBillingSourcesRejectDuplicateAndUnsupportedFilters(t *testing.T) {
	base := seam.BillingSourceConfig{ID: "s", Label: "Source", VendorID: "VENDOR-ANTHROPIC", CredentialEnvironment: "BILLING_KEY"}
	if err := validateBillingSources([]seam.BillingSourceConfig{base, base}); err == nil {
		t.Fatal("duplicate stable source ID was accepted")
	}
	base.ProjectIDs = []string{"project-1"}
	if err := validateBillingSources([]seam.BillingSourceConfig{base}); err == nil {
		t.Fatal("unsupported Anthropic project filter was accepted")
	}
	base.ProjectIDs = nil
	base.WorkspaceIDs = []string{"workspace-1"}
	if err := validateBillingSources([]seam.BillingSourceConfig{base}); err != nil {
		t.Fatalf("Anthropic workspace selection should remain configurable: %v", err)
	}
	base.VendorID = "VENDOR-GOOGLE-CLOUD"
	base.WorkspaceIDs = nil
	if err := validateBillingSources([]seam.BillingSourceConfig{base}); err != nil {
		t.Fatalf("future vendor identity without unsupported filters should remain saveable: %v", err)
	}
}
