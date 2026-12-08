package main

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
)

func TestBuildToolRegistryAdvertisesArtifactAuthoring(t *testing.T) {
	registry, _, _, err := buildToolRegistry(context.Background(), config.Config{DataRoot: t.TempDir()}, "standing-agent", nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, def := range registry.Definitions() {
		if def.Name == "artifact" {
			return
		}
	}
	t.Fatal("artifact was not registered in the provider tool catalog")
}
