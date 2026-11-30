package palacememory_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolface"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolspalace "github.com/jeffpierce/gormlin/internal/tools/palace"
	"github.com/jeffpierce/gormlin/internal/tools/palacememory"
)

type registeredProbe struct {
	store    *palace.Store
	registry *tools.Registry
	logs     *bytes.Buffer
	ctx      context.Context
	next     int
}

func newRegisteredProbe(t *testing.T) *registeredProbe {
	t.Helper()
	logs := &bytes.Buffer{}
	logger := slog.New(slog.NewJSONHandler(logs, nil))
	previous := slog.Default()
	slog.SetDefault(logger)
	t.Cleanup(func() { slog.SetDefault(previous) })
	store, err := palace.Open(context.Background(), t.TempDir(), "main", logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	registry, mounted, unavailable := toolface.MountFamilies([]string{palacememory.FamilyName}, toolface.FamilyDeps{Memory: store})
	if len(mounted) != 1 || len(unavailable) != 0 {
		t.Fatalf("mounted=%v unavailable=%v", mounted, unavailable)
	}
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull, Source: seam.PermissionTierSourceAdminDefault}})
	return &registeredProbe{store: store, registry: registry, logs: logs, ctx: ctx}
}

func (p *registeredProbe) call(t *testing.T, raw string) tools.ToolResult {
	t.Helper()
	p.next++
	args := json.RawMessage(fmt.Sprintf(`{"area":"memory","request":%s}`, raw))
	result, err := p.registry.Run(p.ctx, tools.ToolCall{ID: fmt.Sprintf("refusal-%d", p.next), Name: toolspalace.FamilyName, Arguments: args})
	if err != nil {
		t.Fatalf("registered palace call failed: %v", err)
	}
	return result
}

func TestRegisteredCopyForwardRefusesEditsField(t *testing.T) {
	p := newRegisteredProbe(t)
	seed, err := p.store.Set(context.Background(), "main", seam.PalaceMemory{Subject: "copy edit refusal", MemoryType: "note", Content: "unchanged"})
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"edits":[]`, `"edits":null`} {
		result := p.call(t, fmt.Sprintf(`{"action":"copy_forward","database":"main","memory_id":%d,%s}`, seed.ID, field))
		t.Logf("copy_forward %s result: is_error=%t content=%s", field, result.IsError, result.Content)
		if !result.IsError || !strings.Contains(result.Content, string(seam.CodeProtocolUnqualified)) {
			t.Fatalf("copy_forward accepted edits field %s: is_error=%t content=%s", field, result.IsError, result.Content)
		}
	}
	if strings.Count(p.logs.String(), `"cause":"copy_forward_edits_unsupported"`) != 2 {
		t.Fatalf("missing typed WARN cause for each edits field: %s", p.logs.String())
	}
	page, err := p.store.QueryMemories(context.Background(), seam.PalaceMemoryQuery{Database: "main", Archive: "all", Limit: 100})
	if err != nil || len(page.Memories) != 1 || page.Memories[0].ID != seed.ID {
		t.Fatalf("refused copy created an entry: rows=%+v err=%v", page.Memories, err)
	}
}

func TestRegisteredMalformedEditIDLogsTypedWarning(t *testing.T) {
	p := newRegisteredProbe(t)
	result := p.call(t, `{"action":"edit","database":"main","memory_id":"bad-id","edits":[{"search":"x","replace":"y"}]}`)
	t.Logf("malformed edit id result: is_error=%t content=%s logs=%s", result.IsError, result.Content, p.logs.String())
	if !result.IsError || !strings.Contains(result.Content, string(seam.CodeProtocolUnqualified)) {
		t.Fatalf("malformed id result=%+v", result)
	}
	if !strings.Contains(p.logs.String(), `"msg":"Palace memory tool refusal"`) || !strings.Contains(p.logs.String(), `"cause":"ERR-PROTOCOL-UNQUALIFIED"`) {
		t.Fatalf("malformed id has no typed WARN receipt: %s", p.logs.String())
	}
	if strings.Contains(p.logs.String(), "bad-id") {
		t.Fatalf("malformed input leaked to logs: %s", p.logs.String())
	}
}

func TestRegisteredAgentDefRefusalLogsNoSubject(t *testing.T) {
	p := newRegisteredProbe(t)
	if err := p.store.EnsureAgentsDatabase(context.Background()); err != nil {
		t.Fatal(err)
	}
	secret := "private-agent-subject-7f31"
	seed, err := p.store.Set(context.Background(), palace.AgentsDatabase, seam.PalaceMemory{MemoryType: "agent_def", Subject: secret, Content: "name: private\nenabled: true\n"})
	if err != nil {
		t.Fatal(err)
	}
	result := p.call(t, fmt.Sprintf(`{"action":"copy_forward","database":"agents","memory_id":%d}`, seed.ID))
	t.Logf("agent_def refusal result: is_error=%t content=%s logs=%s", result.IsError, result.Content, p.logs.String())
	if !result.IsError || !strings.Contains(result.Content, string(seam.CodeAgentProtected)) {
		t.Fatalf("agent_def copy result=%+v", result)
	}
	if strings.Contains(p.logs.String(), secret) {
		t.Fatalf("stored agent subject leaked to logs: %s", p.logs.String())
	}
	if !strings.Contains(p.logs.String(), "agent_def_exists") {
		t.Fatalf("guard cause missing from logs: %s", p.logs.String())
	}
}
