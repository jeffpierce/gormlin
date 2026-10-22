package config

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestExecRuntimeOverridesAreWholeMapConfigPatches(t *testing.T) {
	desired := map[string]string{"bash": `C:\tools\bash.exe`}
	updated, err := applyPatch(Defaults(), seam.ConfigApplyCommand{Source: "admin", Patch: seam.ConfigPatch{ExecRuntimes: &desired}})
	if err != nil {
		t.Fatal(err)
	}
	desired["bash"] = `C:\changed\bash.exe`
	if got := updated.Tools.ExecRuntimes["bash"]; got != `C:\tools\bash.exe` {
		t.Fatalf("saved runtime path aliases request map: %q", got)
	}
	empty := map[string]string{}
	cleared, err := applyPatch(updated, seam.ConfigApplyCommand{Source: "admin", Patch: seam.ConfigPatch{ExecRuntimes: &empty}})
	if err != nil {
		t.Fatal(err)
	}
	if len(cleared.Tools.ExecRuntimes) != 0 {
		t.Fatalf("empty whole-map patch left overrides: %#v", cleared.Tools.ExecRuntimes)
	}
}
