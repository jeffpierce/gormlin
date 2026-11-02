package skill

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/skills"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// The skill tool must list and load a bundled skill from the catalog the host
// captures, with no skill directory configured.
func TestSkillToolListsAndLoadsBundledSkill(t *testing.T) {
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
	loaded := call(`{"action":"load","name":"browser"}`)
	if loaded.IsError || !strings.Contains(loaded.Content, "read_accessibility_tree") || !strings.Contains(loaded.Content, "bundled/browser/SKILL.md") {
		t.Fatalf("load: %+v", loaded)
	}
	if missing := call(`{"action":"load","name":"nope"}`); !missing.IsError || !strings.Contains(missing.Content, "skill_not_found") {
		t.Fatalf("missing: %+v", missing)
	}
}
