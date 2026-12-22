package exec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The operator's Deny rules for folders hold for commands as for the file
// tools: no reading, no writing, also below the project.
func TestProjectLinuxFollowsDenyRules(t *testing.T) {
	w := newLinuxWorld(t)
	elsewhere := t.TempDir()
	w.tool.confiner.CacheRoot = filepath.Join(elsewhere, "cache")
	w.file(t, filepath.Join(w.project, "private", "a.txt"), fixtureSecret)
	w.file(t, filepath.Join(w.project, "src", "vendor", "b.txt"), "vendored")
	w.file(t, filepath.Join(w.project, "other", "c.txt"), "other agent")
	w.file(t, filepath.Join(w.added, "private", "d.txt"), fixtureSecret)
	deny := func(agent, subject, path string) {
		w.rules = append(w.rules, seam.PermissionRule{Agent: agent, Subject: subject, Scope: "path:" + path, Level: seam.PermissionDeny})
	}
	deny("*", "fs", filepath.Join(w.project, "private"))
	deny("agent:test", "fs.write", filepath.Join(w.project, "src", "vendor"))
	deny("agent:test", "fs.delete", filepath.Join(w.project, "not", "there"))
	deny("agent:other", "fs", filepath.Join(w.project, "other"))
	deny("agent:test", "fs.read", filepath.Join(w.added, "private"))
	deny("agent:test", "fs.read", elsewhere) // it holds Gormlin's build cache
	_, out := w.run(t, `grep -rs `+fixtureSecret+` . `+w.added+` && echo LEAKED; mv private p2; cat private/a.txt
cat src/vendor/b.txt; echo; echo x > src/vendor/b.txt; rm src/vendor/b.txt; mv src/vendor v2; mv src s2; mkdir -p not/there; echo x > not/there/x
echo x > src/new && cat other/c.txt && ls `+elsewhere+`; echo x > $GOCACHE.probe && echo cache works`)
	t.Log(out)
	for want, count := range map[string]int{fixtureSecret: 0, "vendored": 1, "other agent": 1, "Read-only file system": 4, "Device or resource busy": 2, "cache works": 1} {
		if got := strings.Count(out, want); got != count {
			t.Errorf("%q appears %d times, want %d", want, got, count)
		}
	}
	if _, err := os.Stat(filepath.Join(w.project, "not")); err == nil {
		t.Error("the folder that held a denied place stayed")
	}
	deny("agent:test", "fs.write", w.project)
	if _, err := w.tool.Prepare(projectTestContext(t, w.project), Params{Command: "/bin/true", Args: []string{"x"}}); err == nil || !strings.Contains(err.Error(), "rules denies writing in the project") {
		t.Errorf("a project no file tool may write in: %v", err)
	}
	deny("agent:test", "fs.read", w.base)
	if _, err := w.tool.Prepare(projectTestContext(t, w.project), Params{Command: "/bin/true", Args: []string{"x"}}); err == nil || !strings.Contains(err.Error(), "rules denies reading the project") {
		t.Errorf("a project no file tool may read: %v", err)
	}
}
