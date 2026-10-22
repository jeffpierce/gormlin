package toolface

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/palacememory"
)

func tierTestServer(reader PermissionTierReader, log *slog.Logger, handler tools.RichHandler) *Server {
	face := seam.FaceConfig{ID: "claude-code", Enabled: true, Label: "claude-code",
		Families: []string{palacememory.FamilyName}, Access: seam.PalaceFaceAccess{Default: seam.PalaceAccessWrite}}
	family := fakeFamily{name: palacememory.FamilyName, run: handler}
	return New(Options{Label: face.Identity(), FaceID: face.ID, Access: face.Access, Registry: faceRegistry(family),
		Policy: NewPolicy(face, face.Families), Families: face.Families,
		ReadPermissionTier: reader, Log: log})
}

func toolsCallBody(id int, arguments string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"palace_memory","arguments":%s}}`, id, arguments)
}

func TestToolsCallFailsClosedWhenPermissionModeIsUnavailable(t *testing.T) {
	for _, test := range []struct {
		name   string
		reader PermissionTierReader
	}{
		{name: "reader missing"},
		{name: "read failure", reader: func(context.Context) (seam.ResolvedPermissionTier, error) {
			return seam.ResolvedPermissionTier{}, errors.New("accepted configuration read failed")
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var logs bytes.Buffer
			called := 0
			server := tierTestServer(test.reader, slog.New(slog.NewJSONHandler(&logs, nil)),
				func(context.Context, tools.ToolCall) (tools.ToolResult, error) {
					called++
					return tools.TextResult("ran"), nil
				})
			result := callResult(t, handle(t, server, toolsCallBody(1, `{"action":"save","database":"prime"}`)))
			want := `ERR-TOOL-TIER-UNAVAILABLE: tool face "claude-code" could not read Gormlin's permission mode, so palace_memory save was not run.`
			if !result.IsError || len(result.Content) != 1 || result.Content[0].Text == nil || *result.Content[0].Text != want {
				t.Fatalf("unavailable-mode result = %+v, want %q", result, want)
			}
			if called != 0 {
				t.Fatalf("unavailable mode ran the family %d times", called)
			}
			output := logs.String()
			for _, field := range []string{`"msg":"tool face permission mode unavailable"`,
				`"module":"palace.toolface.mcp"`, `"face":"claude-code"`, `"op_id":`,
				`"decision":"denied"`, `"error_code":"ERR-TOOL-TIER-UNAVAILABLE"`} {
				if !strings.Contains(output, field) {
					t.Errorf("unavailable-mode receipt is missing %s: %s", field, output)
				}
			}
			if strings.Contains(output, "access-aware family ended in an error without asking the face gate") {
				t.Fatalf("unavailable mode produced the misleading face-gate warning: %s", output)
			}
		})
	}
}

func TestToolsCallReadsPermissionModeForEveryCall(t *testing.T) {
	var logs bytes.Buffer
	mode := seam.PermissionTierPlan
	reads, saves := 0, 0
	reader := func(context.Context) (seam.ResolvedPermissionTier, error) {
		reads++
		return seam.ResolvePermissionTier("", "", mode, seam.ConfigRevisionInt(int64(reads))), nil
	}
	handler := func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		var args struct {
			Action   string `json:"action"`
			Database string `json:"database"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil {
			return tools.ToolResult{}, err
		}
		class := seam.PalaceAccessClassRead
		if args.Action == "save" {
			class = seam.PalaceAccessClassWrite
			saves++
		}
		if err := seam.AuthorizePalace(ctx, seam.PalaceAccessRequest{Family: palacememory.FamilyName,
			Action: args.Action, Class: class, Databases: []string{args.Database}}); err != nil {
			return tools.ToolResult{}, err
		}
		return tools.TextResult("ran"), nil
	}
	server := tierTestServer(reader, slog.New(slog.NewJSONHandler(&logs, nil)), handler)
	call := func(id int, arguments string) ToolsCallResult {
		return callResult(t, handle(t, server, toolsCallBody(id, arguments)))
	}

	denied := call(1, `{"action":"save","database":"prime"}`)
	if !denied.IsError || denied.Content[0].Text == nil || !strings.Contains(*denied.Content[0].Text,
		`tool face "claude-code" refused palace_memory save: Gormlin's permission mode is plan, which allows reads only; save needs project or full. The operator chooses the mode with default_permission_tier in Gormlin's settings file (gormlin.json).`) {
		t.Fatalf("plan save result = %+v", denied)
	}
	if query := call(2, `{"action":"query","database":"prime"}`); query.IsError {
		t.Fatalf("plan query was refused: %+v", query)
	}
	mode = seam.PermissionTierProject
	if save := call(3, `{"action":"save","database":"prime"}`); save.IsError {
		t.Fatalf("project save was refused: %+v", save)
	}
	if reads != 3 || saves != 1 {
		t.Fatalf("reader calls=%d family saves=%d; want one read per call and one admitted save", reads, saves)
	}

	var resolvedReceipts int
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("face receipt is not JSON: %v: %s", err, line)
		}
		if record["msg"] != "tool face permission mode resolved" {
			continue
		}
		resolvedReceipts++
		for field, want := range map[string]string{"module": "palace.toolface.mcp", "face": "claude-code",
			"family": palacememory.FamilyName} {
			if got := record[field]; got != want {
				t.Errorf("resolved receipt %s = %v, want %q: %+v", field, got, want, record)
			}
		}
		if opID, ok := record["op_id"].(string); !ok || opID == "" {
			t.Errorf("resolved receipt has no op_id: %+v", record)
		}
		if record["tier"] == "" || record["tier_source"] != "admin_default" || record["config_revision"] == "" {
			t.Errorf("resolved receipt lost mode provenance: %+v", record)
		}
	}
	if resolvedReceipts != 3 {
		t.Fatalf("wrote %d resolved-mode receipts for 3 calls: %s", resolvedReceipts, logs.String())
	}
	if strings.Contains(logs.String(), "access-aware family ended in an error without asking the face gate") {
		t.Fatalf("tier refusal produced the misleading face-gate warning: %s", logs.String())
	}
}
