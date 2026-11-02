package mcpclient

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolface"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestCatalogUsesRawPublicListRequestAgainstOwnedToolFace(t *testing.T) {
	registry := tools.NewRegistry()
	registry.Register(tools.ToolDefinition{
		Name: "fixture.raw", Description: "owned fixture",
		InputSchema: json.RawMessage(`{"type":"object","x-large-integer":9007199254740993}`),
	}, func(context.Context, tools.ToolCall) (string, error) { return "unused", nil })
	face := toolface.New(toolface.Options{Name: "owned-fixture", Version: "test", Registry: registry})
	listening, err := face.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listening.Stop()
	server := struct{ URL string }{URL: "http://" + listening.Address}

	manager := NewManager(context.Background(), nil, nil)
	defer manager.Close()
	cfg := seam.MCPServerConfig{Name: "owned-fixture", Enabled: true, Transport: "streamable-http", URL: server.URL}
	if err := manager.ApplyConfig(context.Background(), []seam.MCPServerConfig{cfg}, 1); err != nil {
		t.Fatalf("connect to owned MCP face: %v", err)
	}
	got, err := manager.Catalog(context.Background(), cfg.Name, true)
	if err != nil {
		t.Fatalf("refresh catalog through public tools/list: %v", err)
	}
	if len(got) != 1 || got[0].Name != "fixture.raw" {
		t.Fatalf("catalog = %+v, want the owned fixture tool", got)
	}
	if !strings.Contains(string(got[0].Descriptor), `9007199254740993`) {
		t.Fatalf("raw descriptor lost its exact schema number: %s", got[0].Descriptor)
	}
}
