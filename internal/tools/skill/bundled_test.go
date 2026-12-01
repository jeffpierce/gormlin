package skill

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/skills"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// The skill tool must list and load a bundled skill from the catalog the host
// captures, with no skill directory configured.
func TestSkillToolListsAndLoadsBundledSkill(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(previous)
	catalog, err := skills.Scan(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{Skills: &catalog})
	call := func(args string) tools.ToolResult {
		result, err := Handler()(ctx, tools.ToolCall{Arguments: []byte(args)})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	listed := call(`{"action":"list"}`)
	if listed.IsError || !strings.Contains(listed.Content, `"name":"deep-research"`) {
		t.Fatalf("list: %+v", listed)
	}
	for _, field := range []string{`"catalog_digest"`, `"config_revision"`, `"sha256"`} {
		if strings.Contains(listed.Content, field) {
			t.Fatalf("list returned host provenance field %s: %s", field, listed.Content)
		}
	}
	loaded := call(`{"action":"load","name":"browser"}`)
	if loaded.IsError || !strings.Contains(loaded.Content, "read_accessibility_tree") || !strings.Contains(loaded.Content, "bundled/browser/SKILL.md") {
		t.Fatalf("load: %+v", loaded)
	}
	for _, field := range []string{`"catalog_digest"`, `"config_revision"`, `"sha256"`} {
		if strings.Contains(loaded.Content, field) {
			t.Fatalf("load returned host provenance field %s: %s", field, loaded.Content)
		}
	}
	if missing := call(`{"action":"load","name":"nope"}`); !missing.IsError || !strings.Contains(missing.Content, "skill_not_found") {
		t.Fatalf("missing: %+v", missing)
	}
	for _, field := range []string{`"config_revision"`, `"catalog_digest"`, `"skill_sha256"`} {
		if !strings.Contains(logs.String(), field) {
			t.Errorf("skill log lost %s: %s", field, logs.String())
		}
	}
}
