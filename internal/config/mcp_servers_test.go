package config

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestMCPServerPatchPreservesOmittedEnvironmentAndClearsExplicitEmpty(t *testing.T) {
	current := []seam.MCPServerConfig{{Name: "remote", Enabled: true, Transport: "stdio", Command: "node", Environment: map[string]string{"TOKEN": "do-not-return"}}}
	updated, err := applyMCPServerItem(current, editMCP("remote", seam.MCPServerPatch{MCPServerConfig: seam.MCPServerConfig{Name: "remote", Enabled: true, Transport: "stdio", Command: "node"}}))
	if err != nil || updated[0].Environment["TOKEN"] != "do-not-return" {
		t.Fatalf("omitted environment was not preserved by exact name: %+v, %v", updated, err)
	}
	cleared, err := applyMCPServerItem(updated, editMCP("remote", seam.MCPServerPatch{MCPServerConfig: seam.MCPServerConfig{Name: "remote", Enabled: true, Transport: "stdio", Command: "node", Environment: map[string]string{}}}))
	if err != nil || cleared[0].Environment == nil || len(cleared[0].Environment) != 0 {
		t.Fatalf("explicit empty environment did not clear literals: %+v, %v", cleared, err)
	}
	view := projectMCPServerViews(updated)
	raw, err := json.Marshal(view)
	if err != nil || strings.Contains(string(raw), "do-not-return") || len(view[0].EnvironmentKeys) != 1 || view[0].EnvironmentKeys[0] != "TOKEN" || view[0].Environment != nil {
		t.Fatalf("public view exposed a literal value: %s, %+v, %v", raw, view, err)
	}
}

func TestMCPServerURLProjectionRedactsSensitivePartsAndPreservesPath(t *testing.T) {
	servers := []seam.MCPServerConfig{{Name: "remote", Transport: "streamable-http", URL: "https://user:secret@example.test/mcp?token=hidden#private"}}
	views := projectMCPServerViews(servers)
	if len(views) != 1 || views[0].URL != "https://example.test/mcp" || !views[0].URLRedacted {
		t.Fatalf("URL projection = %+v", views)
	}
	raw, err := json.Marshal(views)
	if err != nil || strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "hidden") || strings.Contains(string(raw), "private") {
		t.Fatalf("sensitive URL component leaked: %s (%v)", raw, err)
	}
}

func TestMCPServerPatchPreservesExactSavedURLAndNeverStoresMarker(t *testing.T) {
	current := []seam.MCPServerConfig{{Name: "remote", Enabled: true, Transport: "streamable-http", URL: "https://user:secret@example.test/mcp?token=hidden"}}
	patch := seam.MCPServerPatch{MCPServerConfig: seam.MCPServerConfig{Name: "remote", Enabled: true, Transport: "streamable-http", URL: "https://example.test/mcp"}, PreserveURL: true}
	updated, err := applyMCPServerItem(current, editMCP("remote", patch))
	if err != nil || updated[0].URL != current[0].URL {
		t.Fatalf("preserved URL = %+v, %v", updated, err)
	}
	newServer := seam.MCPServerPatch{MCPServerConfig: seam.MCPServerConfig{Name: "new", Enabled: true, Transport: "streamable-http", URL: "https://example.test/mcp"}, PreserveURL: true}
	if _, err := applyMCPServerItem(current, seam.MCPServerItemPatch{Op: seam.ConfigItemAdd, Name: "new", Server: &newServer}); err == nil {
		t.Fatal("preserve_url for an unknown exact server name was accepted")
	}
	plain := seam.MCPServerPatch{MCPServerConfig: seam.MCPServerConfig{Name: "remote", Enabled: true, Transport: "streamable-http", URL: "https://fresh.test/mcp"}}
	updated, err = applyMCPServerItem(current, editMCP("remote", plain))
	if err != nil || updated[0].URL != "https://fresh.test/mcp" {
		t.Fatalf("edited URL = %+v, %v", updated, err)
	}
}

func TestMCPServerShapeValidationKeepsTransportsSeparate(t *testing.T) {
	for _, server := range []seam.MCPServerConfig{
		{Name: "broken", Enabled: true, Transport: "stdio", URL: "https://example.test"},
		{Name: "broken", Enabled: true, Transport: "streamable-http", Command: "node", URL: "https://example.test"},
		{Name: "broken", Enabled: true, Transport: "unknown"},
		{Name: " padded ", Enabled: true, Transport: "stdio", Command: "node"},
	} {
		if err := validateMCPServers([]seam.MCPServerConfig{server}); err == nil {
			t.Errorf("invalid server shape was admitted: %+v", server)
		}
	}
	if err := validateMCPServers([]seam.MCPServerConfig{{Name: "same", Transport: "stdio", Command: "node"}, {Name: "same", Transport: "stdio", Command: "node"}}); err == nil {
		t.Fatal("duplicate stable server names were admitted")
	}
	if err := validateMCPServers([]seam.MCPServerConfig{{Name: "http", Enabled: true, Transport: "streamable-http", URL: "https://example.test/mcp"}}); err != nil {
		t.Fatalf("valid HTTP server was rejected: %v", err)
	}
}

func TestMCPServersWatchedFileInputUsesTheSameAuthority(t *testing.T) {
	base := Defaults()
	base.MCPServers = []seam.MCPServerConfig{{Name: "remote", Enabled: true, Transport: "stdio", Command: "node", Environment: map[string]string{"TOKEN": "kept-private"}}}
	raw, err := json.Marshal([]seam.MCPServerConfig{{Name: "remote", Enabled: true, Transport: "stdio", Command: "node", Arguments: []string{"server.js"}}})
	if err != nil {
		t.Fatal(err)
	}
	updated, from, err := applyOneFileValue(base, seam.ConfigFileValue{Key: "mcp_servers", Value: raw})
	if err != nil || updated.MCPServers[0].Environment["TOKEN"] != "kept-private" || from["MCPServers"] != "file" {
		t.Fatalf("watched file did not use whole-list config authority: %+v from=%v err=%v", updated.MCPServers, from, err)
	}
}

func TestMCPServersDecodeThroughStartupAndWatchedFileInput(t *testing.T) {
	servers := []seam.MCPServerConfig{
		{Name: "fixture-stdio", Enabled: true, Transport: "stdio", Command: "fixture-mcp"},
		{Name: "fixture-http", Enabled: true, Transport: "streamable-http", URL: "https://example.test/mcp"},
		{Name: "fixture-sse", Enabled: false, Transport: "sse", URL: "https://example.test/events"},
	}
	raw, err := json.Marshal(map[string]any{"mcp_servers": servers})
	if err != nil {
		t.Fatal(err)
	}
	decoded := decodeFileConfig(raw)
	if len(decoded.issues) != 0 || len(decoded.inputFields) != 1 || decoded.inputFields[0].Key != "mcpServers" {
		fieldKeys := make([]string, len(decoded.inputFields))
		for i, field := range decoded.inputFields {
			fieldKeys[i] = field.Key
		}
		t.Fatalf("MCP server file field was not recognized: issues=%v keys=%v", decoded.issues, fieldKeys)
	}

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "gormlin.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	seeded, sources, err := SeedWithOptions(Flags{DataRoot: root}, InitialSeedOptions{}, slog.New(slog.DiscardHandler))
	if err != nil || len(seeded.MCPServers) != len(servers) {
		t.Fatalf("startup did not apply MCP servers: count=%d err=%v", len(seeded.MCPServers), err)
	}
	from := map[string]string{}
	for _, source := range sources {
		from[source.Field] = source.From
	}
	if from["MCPServers"] != "file" {
		t.Fatalf("startup source for MCP servers = %q, want file", from["MCPServers"])
	}

	input, report, err := ReadBootstrapFileReport(root)
	issues := report.Keys
	if err != nil || len(issues) != 0 {
		t.Fatalf("watched-file reader rejected MCP server field: issues=%v err=%v", issues, err)
	}
	watched, skipped, applied, err := applyBootstrapFileInput(Defaults(), &input, false)
	if err != nil || len(skipped) != 0 || len(watched.MCPServers) != len(servers) || applied["MCPServers"] != "file" {
		t.Fatalf("watched-file authority did not apply MCP servers: count=%d skipped=%+v applied=%v err=%v", len(watched.MCPServers), skipped, applied, err)
	}
}

func TestSameDigestMCPFileKeyCatchesUpFromExistingPerKeyLayer(t *testing.T) {
	servers := []seam.MCPServerConfig{{Name: "file-server", Enabled: true, Transport: "stdio", Command: "fixture-mcp"}}
	fileProfiles := []seam.PalaceProfile{{Name: "file-profile", Standing: true, Databases: []string{"file_db"}}}
	faces := []seam.FaceConfig{DefaultPalaceToolFace()}
	raw, err := json.Marshal(map[string]any{"mcp_servers": servers, "palace_profiles": fileProfiles, "palace_tool_faces": faces})
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "gormlin.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	input, report, err := ReadBootstrapFileReport(root)
	issues := report.Keys
	if err != nil || len(issues) != 0 {
		t.Fatalf("current reader rejected fixture: issues=%v err=%v", issues, err)
	}

	// This models the actual durable snapshot: the old reader recorded two
	// known keys and the same whole-file digest, but could not record mcpServers.
	base := Defaults()
	base.BootstrapFileDigest = input.Digest
	base.BootstrapFileLayer = map[string]string{}
	for _, field := range input.Fields {
		if field.Key != "mcpServers" {
			base.BootstrapFileLayer[field.Key] = field.Hash
		}
	}
	base.PalaceProfiles = []seam.PalaceProfile{{Name: "admin-profile", Standing: false, Databases: []string{"admin_db"}}}
	if !BootstrapFileInputNeedsApply(base, &input) {
		t.Fatal("same digest with an unrecorded recognized field was treated as already applied")
	}
	updated, skipped, applied, err := applyBootstrapFileInput(base, &input, false)
	if err != nil || len(skipped) != 0 {
		t.Fatalf("same-digest migration failed: skipped=%+v err=%v", skipped, err)
	}
	if len(updated.MCPServers) != 1 || updated.MCPServers[0].Name != "file-server" || applied["MCPServers"] != "file" {
		t.Fatalf("newly recognized key did not catch up: servers=%+v applied=%v", updated.MCPServers, applied)
	}
	if len(updated.PalaceProfiles) != 1 || updated.PalaceProfiles[0].Name != "admin-profile" || updated.PalaceProfiles[0].Databases[0] != "admin_db" {
		t.Fatalf("legacy digest reasserted an existing saved field: %+v", updated.PalaceProfiles)
	}
	if len(updated.BootstrapFileLayer) != 3 || updated.BootstrapFileLayer["mcpServers"] == "" {
		t.Fatalf("migration did not persist the recognized per-key baseline: %+v", updated.BootstrapFileLayer)
	}
	if BootstrapFileInputNeedsApply(updated, &input) {
		t.Fatal("matching per-key layer still requests application")
	}
}
