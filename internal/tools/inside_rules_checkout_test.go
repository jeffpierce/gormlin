package tools_test

import (
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// eachInsideWorker is eachInside for a worker whose checkout is deep/x in the
// folder that is deleted or moved. own holds the operator's project, which has
// only the folder secret.
func eachInsideWorker(t *testing.T, check func(c *insideCase, own, operator string, asWorker func())) {
	t.Helper()
	eachInside(t, func(c *insideCase) {
		own := filepath.Join(filepath.Dir(c.project), "own")
		operator := filepath.Join(own, "operator")
		writeFixtureFile(c.t, filepath.Join(operator, "secret", "hidden.txt"), "operator's")
		check(c, own, operator, func() { c.asWorker(operator, c.in("deep/x")) })
	})
}

func TestFolderAroundACheckoutHonorsADenyAboveTheProject(t *testing.T) {
	eachInsideWorker(t, func(c *insideCase, own, operator string, asWorker func()) {
		c.rule("fs", own, seam.PermissionDeny)
		asWorker()
		c.refuses("a rule above the operator's project")
		c.rule("fs."+c.action, operator, seam.PermissionAlwaysAllow)
		if c.action == "move" {
			c.rule("fs.read", operator, seam.PermissionAlwaysAllow)
		}
		asWorker()
		c.goesThrough("a more specific Allow on the operator's project")
	})
}

func TestFolderAroundACheckoutHonorsARuleInTheProject(t *testing.T) {
	for _, path := range []string{"secret", "secret/hidden.txt", "one.txt"} { // the operator has no one.txt
		eachInsideWorker(t, func(c *insideCase, _, operator string, asWorker func()) {
			c.rule("fs", filepath.Join(operator, filepath.FromSlash(path)), seam.PermissionDeny)
			asWorker()
			c.refuses("a rule on " + path + " in the operator's project")
			c.rules = nil
			c.rule("fs", filepath.Join(operator, "missing"), seam.PermissionDeny)
			asWorker()
			c.goesThrough("a rule on nothing the checkout has")
		})
	}
}

// A move can also put a folder where the checkout is expected.
func TestFolderIsNotMovedAroundACheckoutOntoADeniedPath(t *testing.T) {
	eachInsideWorker(t, func(c *insideCase, own, operator string, _ func()) {
		if c.action != "move" {
			return
		}
		for _, path := range []string{own, filepath.Join(operator, "secret")} {
			c.rules = nil
			c.rule("fs", path, seam.PermissionDeny)
			c.asWorker(operator, filepath.Join(c.moved, "deep", "x"))
			c.refuses("a denied path in the destination")
		}
	})
}
