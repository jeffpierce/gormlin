package tools_test

import (
	"context"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestOpaqueFileURLIsParsedOrRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		path, isFile, err := tools.FileURLPath("file:C:/project/inside.txt")
		if err != nil || !isFile || path != filepath.FromSlash("C:/project/inside.txt") {
			t.Fatalf("opaque absolute file URL: path=%q isFile=%v err=%v", path, isFile, err)
		}
	}
	if _, isFile, err := tools.FileURLPath("file:relative.txt"); !isFile || err == nil {
		t.Fatalf("relative opaque file URL should be unresolvable: isFile=%v err=%v", isFile, err)
	}
	policy := tools.TierPolicy{}
	decision := policy.Decide(context.Background(), tools.Origin{PermissionTier: seam.ResolvedPermissionTier{
		Tier: seam.PermissionTierProject, Source: seam.PermissionTierSourceConversation}, WorkspaceRoots: []string{t.TempDir()}},
		"browser", "navigate", tools.Resource{Kind: "url", Primary: "file:relative.txt"})
	if decision.Allow || decision.Code != tools.CodeToolTierDenied || !strings.Contains(decision.Reason, "could not be parsed") {
		t.Fatalf("unparseable opaque URL decision = %+v", decision)
	}
}
