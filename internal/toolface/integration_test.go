// ported from the earlier implementation's MCP server integration test.
// ported 2026-09-21
// seam adaptation: the earlier implementation drove a real palace.DBManager through its palace
// Tool; Gormlin reaches Palace only through internal/seam services, so this drives
// the REAL palace_memory family (internal/tools/palacememory, mounted by the
// real MountFamilies path a face uses at bring-up) over a fake
// seam.PalaceMemoryService. The face is the subject here, not the store: what
// this proves is that a client's tools/call arrives at the owning service with
// its arguments intact, under this face's identity, and that a family the face
// does not expose is neither listed nor callable. A durable effect against real
// bytes is the live witness's job, not this test's.
// divergences: the earlier implementation's Identity-as-default-database rows are not carried —
// Gormlin's families require an explicit database and this face supplies no default,
// which is the correct posture for a caller that "reached the port".
package toolface

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	toolspalace "github.com/jeffpierce/gormlin/internal/tools/palace"
	"github.com/jeffpierce/gormlin/internal/tools/palacegraph"
	"github.com/jeffpierce/gormlin/internal/tools/palacememory"
)

// recordingMemory is a fake seam.PalaceMemoryService: it records what the face
// handed the owning service and answers with a receipt. It owns no bytes.
type recordingMemory struct {
	mutations []seam.PalaceMemoryMutation
	queries   []seam.PalaceMemoryQuery
}

func (m *recordingMemory) QueryMemories(_ context.Context, q seam.PalaceMemoryQuery) (seam.PalaceMemoryPage, error) {
	m.queries = append(m.queries, q)
	return seam.PalaceMemoryPage{Database: q.Database, Total: 1, Limit: q.Limit, Memories: []seam.PalaceMemorySummary{
		{ID: 7, Subject: "tool face witness", MemoryType: "test", UpdatedAt: "2026-09-21T00:00:00Z"},
	}}, nil
}

func (m *recordingMemory) ReadMemory(_ context.Context, database string, id int64) (seam.PalaceMemory, error) {
	return seam.PalaceMemory{ID: id, Subject: "tool face witness", Content: "reachable over MCP"}, nil
}

func (m *recordingMemory) MutateMemory(_ context.Context, mutation seam.PalaceMemoryMutation) (seam.PalaceMemoryReceipt, error) {
	m.mutations = append(m.mutations, mutation)
	saved := mutation.Memory
	saved.ID = 7
	return seam.PalaceMemoryReceipt{
		CommandID: mutation.CommandID, Database: mutation.Database, Action: mutation.Action,
		Memory: saved, SavedAt: "2026-09-21T00:00:00Z",
	}, nil
}

// TestIntegration_ExposedFamilyOverHTTP is this package's point in one test: the
// real Palace memory family, mounted by the real per-face mount path, served
// over the real HTTP face, driven the way an external MCP client drives it —
// and the family this face does not expose absent from the list and refused on
// call with the face named.
func TestIntegration_ExposedFamilyOverHTTP(t *testing.T) {
	memory := &recordingMemory{}
	face := seam.FaceConfig{
		ID:       "witness",
		Enabled:  true,
		Label:    "witness-face",
		Listen:   seam.DefaultFaceListen,
		Families: []string{palacememory.FamilyName},
		// The save below must reach the service, so this face may write.
		Access: seam.PalaceFaceAccess{Default: seam.PalaceAccessWrite},
	}
	registry, mounted, unavailable := MountFamilies(face.Families, FamilyDeps{Memory: memory})
	if len(mounted) != 1 || len(unavailable) != 0 {
		t.Fatalf("mount = %v, unavailable = %v, want exactly [%s]", mounted, unavailable, palacememory.FamilyName)
	}
	s := New(Options{
		Name: "gormlin-palace", Version: "test",
		Label:              face.Identity(),
		FaceID:             face.ID,
		Access:             face.Access,
		Registry:           registry,
		Policy:             NewPolicy(face, mounted),
		ReadPermissionTier: fullPermissionTierReader(), RoleTools: testRoleTools,
		Families: mounted,
	})
	ts := serve(s)
	defer ts.Close()

	callRaw := func(id int, params string) (ToolsCallResult, *ErrorObject) {
		t.Helper()
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":%s}`, id, params)
		resp := post(t, ts, body, nil)
		defer resp.Body.Close()
		var envelope struct {
			Result ToolsCallResult `json:"result"`
			Error  *ErrorObject    `json:"error"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return envelope.Result, envelope.Error
	}
	call := func(id int, params string) ToolsCallResult {
		t.Helper()
		result, rpcErr := callRaw(id, params)
		if rpcErr != nil {
			t.Fatalf("rpc error %d: %s", rpcErr.Code, rpcErr.Message)
		}
		return result
	}

	// tools/list serves exactly one tool, the consolidated palace tool, whose
	// only area is the configured family and whose description carries that
	// family's own description untrimmed.
	var list ToolsListResult
	decodeResult(t, handle(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`), &list)
	if len(list.Tools) != 1 || list.Tools[0].Name != toolspalace.FamilyName {
		t.Fatalf("tools/list served %+v, want exactly [%s]", list.Tools, toolspalace.FamilyName)
	}
	var schema struct {
		Properties struct {
			Area struct {
				Enum []string `json:"enum"`
			} `json:"area"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(list.Tools[0].InputSchema, &schema); err != nil || len(schema.Properties.Area.Enum) != 1 || schema.Properties.Area.Enum[0] != "memory" {
		t.Fatalf("served palace areas = %v (%v), want exactly [memory]", schema.Properties.Area.Enum, err)
	}
	if !strings.Contains(list.Tools[0].Description, palacememory.Definition().Description) {
		t.Errorf("served description does not carry the family's own description whole")
	}

	// save: the arguments reach the owning service intact, by the family's
	// retained name, which stays callable on the face that exposes it.
	saved := call(2, `{"name":"palace_memory","arguments":{"action":"save","database":"witness","command_id":"cmd-1","memory":{"id":0,"subject":"tool face witness","content":"reachable over MCP","memory_type":"test"}}}`)
	if saved.IsError {
		t.Fatalf("save came back as an error: %s", *saved.Content[0].Text)
	}
	if len(memory.mutations) != 1 {
		t.Fatalf("the owning service saw %d mutations, want 1", len(memory.mutations))
	}
	if got := memory.mutations[0]; got.Database != "witness" || got.Action != "save" ||
		got.CommandID != "cmd-1" || got.Memory.Content != "reachable over MCP" {
		t.Errorf("mutation reached the service altered: %+v", got)
	}

	// query: read back through the same face.
	queried := call(3, `{"name":"palace_memory","arguments":{"action":"query","database":"witness","text":"witness"}}`)
	if queried.IsError {
		t.Fatalf("query came back as an error: %s", *queried.Content[0].Text)
	}
	if len(memory.queries) != 1 || memory.queries[0].Database != "witness" {
		t.Errorf("query reached the service altered: %+v", memory.queries)
	}

	// The family this face does not expose is absent from the list above and
	// refused here, with the face named, because the remedy is edited per face.
	// A family the face never mounted is not in its registry at all, so the
	// refusal is the unknown-tool protocol error; a family that IS mounted but
	// unexposed is refused as an execution result instead (see
	// TestToolsCall_UnexposedFamilyIsRefusedAndNamesTheFace). Both name the face.
	_, rpcErr := callRaw(4, `{"name":"`+palacegraph.FamilyName+`","arguments":{"action":"context"}}`)
	if rpcErr == nil {
		t.Fatal("an unexposed family must be refused")
	}
	if !strings.Contains(rpcErr.Message, "witness-face") || !strings.Contains(rpcErr.Message, palacegraph.FamilyName) {
		t.Errorf("refusal does not name the face and the family: %q", rpcErr.Message)
	}
	// The consolidated tool offers no way around that: an area for a family
	// this face does not expose is refused too.
	viaPalace, rpcErr := callRaw(5, `{"name":"palace","arguments":{"area":"graph","request":{"action":"context"}}}`)
	if rpcErr == nil && !viaPalace.IsError {
		t.Fatalf("an unexposed family was reachable through the palace tool: %+v", viaPalace)
	}
}

// TestIntegration_OverBoundBodyIsRefused: an over-bound POST refuses 413 naming
// the bound, rather than being half-read into a parse error.
func TestIntegration_OverBoundBodyIsRefused(t *testing.T) {
	s := New(Options{
		Label:        testFaceLabel,
		Registry:     faceRegistry(notifyFamily),
		MaxBodyBytes: 64,
	})
	ts := serve(s)
	defer ts.Close()

	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"notify","arguments":{"msg":"` +
		strings.Repeat("x", 500) + `"}}}`
	resp := post(t, ts, body, nil)
	defer resp.Body.Close()
	if resp.StatusCode != 413 {
		t.Fatalf("over-bound body: status %d, want 413", resp.StatusCode)
	}
	buf := make([]byte, 512)
	n, _ := resp.Body.Read(buf)
	if !strings.Contains(string(buf[:n]), "64") {
		t.Errorf("413 does not name the bound it enforced: %q", string(buf[:n]))
	}
}
