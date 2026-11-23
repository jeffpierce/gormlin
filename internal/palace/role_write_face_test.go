package palace

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A tool face serving the Prime role may edit roles and tool lists (the project
// lead's ruling, gormlin:158); a face serving any other role, or one whose role
// is unknown, is refused. The operator's Memory Bank is never refused.
func TestToolFaceRoleWrites(t *testing.T) {
	s, ctx := agentEntriesStore(t)
	role := saveAgentEntry(t, s, ctx, "role", "worker role", "tools[1]: fs.read\nDo the work.")
	widen := seam.PalaceMemory{ID: role, MemoryType: "role", Subject: "worker role", Content: "tools[1]: *\nDo the work."}
	narrow := seam.PalaceMemory{ID: role, MemoryType: "role", Subject: "worker role", Content: "tools[1]: fs.read\nDo the work."}

	face := func(faceRole string) seam.WriterStamp {
		return seam.WriterStamp{Kind: seam.WriterKindToolFace, Principal: seam.FacePrincipal("codex"), FaceRole: faceRole, OperationID: "op"}
	}
	for _, other := range []string{"agent:worker", ""} {
		if _, err := s.Set(seam.WithWriter(ctx, face(other)), AgentsDatabase, widen); err == nil || !strings.Contains(err.Error(), string(seam.CodeRoleWriteDenied)) {
			t.Fatalf("face serving %q widened a role's tool list: %v", other, err)
		}
	}
	// A face that carries Prime's id only as its principal, not as its role, is not Prime.
	spoof := seam.WriterStamp{Kind: seam.WriterKindToolFace, Principal: string(seam.StandingAgentID), OperationID: "op"}
	if _, err := s.Set(seam.WithWriter(ctx, spoof), AgentsDatabase, widen); err == nil {
		t.Fatal("a face stamp with Prime as principal but no face role was allowed")
	}
	if _, err := s.Set(seam.WithWriter(ctx, face(string(seam.StandingAgentID))), AgentsDatabase, widen); err != nil {
		t.Fatalf("a face serving Prime was refused a tool list edit: %v", err)
	}
	// Create a standing agent through the same face.
	mint := seam.PalaceMemory{MemoryType: "agent_def", Subject: "agent:minted", Content: "name: \"Minted\"\nenabled: true\n"}
	if _, err := s.Set(seam.WithWriter(ctx, face(string(seam.StandingAgentID))), AgentsDatabase, mint); err != nil {
		t.Fatalf("a face serving Prime was refused creating a standing agent: %v", err)
	}
	if _, err := s.Set(roleWriterCtx("", seam.WriterKindMemoryBankGUI), AgentsDatabase, narrow); err != nil {
		t.Fatalf("the operator's Memory Bank was refused a tool list edit: %v", err)
	}
}
