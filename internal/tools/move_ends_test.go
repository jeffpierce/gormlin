package tools_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// An Allow on the folder that is moved says nothing about where its entries
// land, also when it is about moving and the Deny there is about all of fs.
func TestAllowOnAMovedFolderDoesNotOpenADeniedDestination(t *testing.T) {
	eachInside(t, func(c *insideCase) {
		if c.action != "move" {
			return
		}
		c.rule("fs.move", c.work, seam.PermissionAlwaysAllow)
		c.rule("fs", filepath.Join(c.moved, "deep", "x", "one.txt"), seam.PermissionDeny)
		c.refuses("an entry that lands on a denied path")
		c.rules = nil
		c.rule("fs.move", filepath.Dir(c.moved), seam.PermissionAlwaysAllow)
		c.rule("fs.move", c.in("deep/x/one.txt"), seam.PermissionDeny)
		c.refuses("an Allow around both and a Deny on the entry")
		c.rules = nil
		c.rule("fs.move", c.moved, seam.PermissionAlwaysAllow)
		c.rule("fs", c.in("deep/x/one.txt"), seam.PermissionDeny)
		c.refuses("an Allow on the destination and a denied entry")
		c.rule("fs.move", c.in("deep/x/one.txt"), seam.PermissionAlwaysAllow)
		c.refuses("an entry that may be moved and not read")
		c.rule("fs.read", c.in("deep/x/one.txt"), seam.PermissionAlwaysAllow)
		c.goesThrough("each end of the entry has its own Allow")
	})
}

// One question for a move that both ends ask about, and its yes holds for what
// goes along at both.
func TestAnswerForBothEndsCoversTheEntries(t *testing.T) {
	eachInside(t, func(c *insideCase) {
		if c.action != "move" {
			return
		}
		c.rule("fs", c.work, seam.PermissionAsk)
		c.rule("fs", c.moved, seam.PermissionAsk)
		c.rule("fs.move", filepath.Join(c.moved, "deep"), seam.PermissionAsk)
		if result := c.run(); !result.IsError || c.asked != 1 {
			c.t.Fatalf("a third rule nobody was shown: asked %d times: %s", c.asked, result.Content)
		}
		c.rules, c.asked = c.rules[:len(c.rules)-1], 0
		c.goesThrough("both answered rules")
		if c.asked != 1 {
			c.t.Errorf("asked %d times", c.asked)
		}
	})
}

// A copy or move of a file, for real: nothing changes while one end is denied.
func TestFileMoveNeedsBothPlacesAllowed(t *testing.T) {
	for _, tier := range []seam.PermissionTier{seam.PermissionTierProject, seam.PermissionTierFull} {
		for _, copies := range []bool{false, true} {
			for _, ends := range [][2]string{{"from", "a"}, {"a", "from"}} {
				f := newDecidedFixture(t)
				f.tier = tier
				f.rule("fs.move", f.at("from"), seam.PermissionAlwaysAllow)
				f.rule("fs", f.at("a"), seam.PermissionDeny)
				source := map[string]string{"from": "from/s.txt", "a": "a/x.txt"}[ends[0]]
				before := contentsOf(t, f.project)
				result := f.call("fs", map[string]any{"action": "move", "source": source, "destination": ends[1] + "/n.txt", "copy": copies})
				if !result.IsError || contentsOf(t, f.project) != before {
					t.Errorf("%s copy %t from %s to %s: %s", tier, copies, ends[0], ends[1], result.Content)
				}
			}
		}
	}
}

// A link is decided about where it lies. An Allow there lets the link go, and
// opens nothing of what it leads to.
func TestAllowOnALinksFolderDoesNotOpenWhereItLeads(t *testing.T) {
	for _, args := range []map[string]any{{"action": "delete", "path": "other/link"}, {"action": "move", "source": "other/link", "destination": "other/new"}} {
		f := newDecidedFixture(t)
		linkDir(t, f.at("a"), f.at("other/link"))
		f.rule("fs."+args["action"].(string), f.at("other"), seam.PermissionAlwaysAllow)
		f.rule("fs", f.at("a"), seam.PermissionDeny)
		before := contentsOf(t, f.at("a"))
		for _, below := range []map[string]any{{"action": "delete", "path": "other/link/x.txt"}, {"action": "move", "source": "other/link/x.txt", "destination": "other/new"}} {
			if result := f.call("fs", below); !result.IsError {
				t.Errorf("%v below the link: %s", below["action"], result.Content)
			}
		}
		if result := f.call("fs", args); result.IsError {
			t.Errorf("%v: %s", args["action"], result.Content)
		}
		if _, err := os.Lstat(f.at("other/link")); !os.IsNotExist(err) {
			t.Errorf("%v: the link is still there: %v", args["action"], err)
		}
		if now := contentsOf(t, f.at("a")); now != before {
			t.Errorf("%v: the denied folder changed:\n%s", args["action"], now)
		}
	}
}
