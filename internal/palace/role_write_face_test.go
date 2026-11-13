package palace

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A tool face serving the Prime role is still a face, not Prime inside Gormlin:
// it cannot edit roles or tool lists (the project lead's ruling); the operator still can.
func TestFaceServingPrimeRoleCannotWriteRoles(t *testing.T) {
	s, ctx := agentEntriesStore(t)
	role := saveAgentEntry(t, s, ctx, "role", "worker role", "tools[1]: fs.read\nDo the work.")
	widen := seam.PalaceMemory{ID: role, MemoryType: "role", Subject: "worker role", Content: "tools[1]: *\nDo the work."}

	for _, faceID := range []string{"prime-face", ""} {
		stamp := seam.WriterStamp{Kind: seam.WriterKindToolFace, OperationID: "op"}
		if faceID != "" {
			stamp.Principal = seam.FacePrincipal(faceID)
		}
		if _, err := s.Set(seam.WithWriter(ctx, stamp), AgentsDatabase, widen); err == nil || !strings.Contains(err.Error(), string(seam.CodeRoleWriteDenied)) {
			t.Fatalf("face %q widened a role's tool list: %v", faceID, err)
		}
	}
	operator := roleWriterCtx("", seam.WriterKindMemoryBankGUI)
	if _, err := s.Set(operator, AgentsDatabase, widen); err != nil {
		t.Fatalf("the operator's Memory Bank was refused a tool list edit: %v", err)
	}
}
