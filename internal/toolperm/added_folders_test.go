package toolperm

import (
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAddedFoldersAreNonDenyPathRulesForTheCall(t *testing.T) {
	rules := []seam.PermissionRule{
		{Subject: "fs.read", Agent: "*", Scope: "path:/data/a", Level: seam.PermissionAlwaysAllow},
		{Subject: "fs", Agent: "*", Scope: "path:/data/b", Level: seam.PermissionAsk},
		{Subject: "*", Agent: "builder", Scope: "path:/data/c", Level: seam.PermissionAlwaysAllow},
		{Subject: "fs", Agent: "*", Scope: "path:/data/denied", Level: seam.PermissionDeny},
		{Subject: "fs.write", Agent: "*", Scope: "path:/data/write-only", Level: seam.PermissionAlwaysAllow},
		{Subject: "fs.read", Agent: "*", Scope: "*", Level: seam.PermissionAlwaysAllow},
		{Subject: "fs.read", Agent: "other", Scope: "path:/data/other-agent", Level: seam.PermissionAlwaysAllow},
		{Subject: "fs.read", Agent: "*", Scope: "origin:https://example.com", Level: seam.PermissionAlwaysAllow},
	}
	got := AddedFolders(rules, SubjectChain("fs", "read", "", ""), "builder", true)
	want := []AddedFolder{
		{Path: "/data/a", RuleKey: "fs.read | * | path:/data/a"},
		{Path: "/data/b", RuleKey: "fs | * | path:/data/b"},
		{Path: "/data/c", RuleKey: "* | builder | path:/data/c"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("added folders = %+v, want %+v", got, want)
	}
	// A browser read cannot raise an Ask, so it takes only Always allow folders.
	alwaysOnly := AddedFolders(rules, SubjectChain("fs", "read", "", ""), "builder", false)
	if want := []AddedFolder{want[0], want[2]}; !reflect.DeepEqual(alwaysOnly, want) {
		t.Fatalf("always-allow folders = %+v, want %+v", alwaysOnly, want)
	}
}
