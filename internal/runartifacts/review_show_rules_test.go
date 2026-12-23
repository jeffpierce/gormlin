package runartifacts

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/review"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
	reviewtool "github.com/jeffpierce/gormlin/internal/tools/review"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

// A file in a folder the person closed is not shown by review_show, in any
// access mode, and the refusal does not name it.
func TestReviewShowFollowsFolderRules(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("USERPROFILE", filepath.Join(root, "home"))
	commitRepository(t, root, "public")
	secret := filepath.Join(root, "closed-folder")
	put(t, filepath.Join(secret, "x.txt"), "protected")
	gitTest(t, root, "add", "closed-folder/x.txt")
	gitTest(t, root, "-c", "user.name=T", "-c", "user.email=t@example.invalid", "commit", "-qm", "changes")
	for _, tier := range []seam.PermissionTier{seam.PermissionTierProject, seam.PermissionTierFull} {
		for _, closed := range []bool{true, false} {
			var rules []seam.PermissionRule
			if closed {
				rules = []seam.PermissionRule{{Subject: "fs", Scope: "path:" + secret, Agent: "*", Level: seam.PermissionDeny}}
			}
			authority, err := toolperm.New(toolperm.Deps{Questions: askuser.New(), Config: localConfig{}, Security: func() (seam.SecurityConfig, uint64) { return seam.SecurityConfig{Permissions: rules}, 1 }})
			if err != nil {
				t.Fatal(err)
			}
			h, err := homes.Open(t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			store := review.NewStore(h, nil, nil)
			host, err := review.NewHostWithCoAuthors(context.Background(), store, nil, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(host.Close)
			if err := host.Load(); err != nil {
				t.Fatal(err)
			}
			registry := tools.NewRegistry(tools.TierPolicy{SecurityRules: func() []seam.PermissionRule { return rules }})
			registry.SetPermissions(authority, nil)
			registry.MustMountFamily(tools.DAGFamily, tools.Member{Prefix: "review_", Def: reviewtool.ShowDefinition(), Handler: reviewtool.ShowHandler(store, workspace.Root{Path: root})})
			execution := tools.ExecutionContext{OperationID: "op", WorkspaceRoot: root, PermissionTier: seam.ResolvedPermissionTier{Tier: tier}, AcceptedOrigin: &seam.AcceptedOrigin{}}
			arguments, _ := json.Marshal(map[string]any{"action": "review_show", "intent": "look", "from_commit": "HEAD~1", "to_commit": "HEAD"})
			got, err := registry.Run(tools.WithExecutionContext(context.Background(), execution), tools.ToolCall{ID: "call", Name: "dag", Arguments: arguments})
			if err != nil || got.IsError != closed || strings.Contains(got.Content, "closed-folder") {
				t.Fatalf("%s closed=%v: error=%v %s %v", tier, closed, got.IsError, got.Content, err)
			}
			shown, err := host.Query(context.Background(), seam.SurfaceEndpoint{}, seam.ReviewQuery{Action: "shown"})
			if err != nil || (shown.Proposal == nil) != closed {
				t.Fatalf("%s closed=%v: the pane was told %+v, %v", tier, closed, shown.Proposal, err)
			}
		}
	}
}
