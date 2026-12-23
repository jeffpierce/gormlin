package tools_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// insideCase deletes or moves the folder work, which holds open.txt,
// deep/x/one.txt, deep/x/secret/hidden.txt and deep/x/secret/pub/ok.txt.
type insideCase struct {
	*decidedFixture
	action, work, moved string
	approvals           int
}

func (c *insideCase) in(path string) string { return filepath.Join(c.work, filepath.FromSlash(path)) }

func (c *insideCase) fill() {
	for path, body := range map[string]string{"open.txt": "open", "deep/x/one.txt": "one", "deep/x/secret/hidden.txt": "hidden", "deep/x/secret/pub/ok.txt": "ok"} {
		writeFixtureFile(c.t, c.in(path), body)
	}
}

func (c *insideCase) args(path, to string) map[string]any {
	if c.action == "move" {
		return map[string]any{"action": "move", "source": path, "destination": to}
	}
	return map[string]any{"action": "delete", "path": path, "recursive": true}
}

func (c *insideCase) run() tools.ToolResult { return c.call("fs", c.args(c.work, c.moved)) }

// refuses requires that the call is refused as a whole in plain words, asks
// nobody and leaves every file.
func (c *insideCase) refuses(why string) {
	c.t.Helper()
	all := filepath.Dir(c.project)
	before := contentsOf(c.t, all)
	c.asked, c.approvals = 0, 0
	result := c.run()
	if after := contentsOf(c.t, all); after != before {
		c.t.Fatalf("%s: files changed:\n%s\nwas:\n%s", why, after, before)
	}
	nothing := map[string]string{"delete": "Nothing was deleted.", "move": "Nothing was moved."}[c.action]
	if !result.IsError || !strings.Contains(result.Content, "The operator's permission rules protect something inside this folder. "+nothing) {
		c.t.Errorf("%s: %s", why, result.Content)
	}
	for _, name := range []string{"one", "secret", "hidden", "deep"} {
		if strings.Contains(result.Content, name) {
			c.t.Errorf("%s: the refusal names %q: %s", why, name, result.Content)
		}
	}
	if result.Failure == nil || result.Failure.Kind != tools.FailureRefused || result.Failure.Cause.Type != "permission_rule_inside_folder" {
		c.t.Errorf("%s: failure %+v", why, result.Failure)
	}
	if c.asked != 0 || c.approvals != 0 {
		c.t.Errorf("%s: asked %d times, approvals %d", why, c.asked, c.approvals)
	}
}

func (c *insideCase) goesThrough(why string) {
	c.t.Helper()
	if result := c.run(); result.IsError {
		c.t.Fatalf("%s: %s", why, result.Content)
	}
	if _, err := os.Lstat(c.work); !os.IsNotExist(err) {
		c.t.Fatalf("%s: the folder is still there: %v", why, err)
	}
	if c.action == "move" {
		if _, err := os.Lstat(filepath.Join(c.moved, "deep", "x", "one.txt")); err != nil {
			c.t.Fatalf("%s: %v", why, err)
		}
	}
}

func eachInside(t *testing.T, check func(c *insideCase)) {
	t.Helper()
	for _, place := range []struct {
		name    string
		tier    seam.PermissionTier
		outside bool
	}{{"project", seam.PermissionTierProject, false}, {"full", seam.PermissionTierFull, false}, {"full outside", seam.PermissionTierFull, true}} {
		for _, action := range []string{"delete", "move"} {
			t.Run(place.name+"/"+action, func(t *testing.T) {
				c := &insideCase{decidedFixture: newDecidedFixture(t), action: action}
				c.tier, c.agent, c.work, c.moved = place.tier, "sandy", c.at("work"), c.at("moved")
				if place.outside {
					c.work, c.moved = filepath.Join(c.outside, "work"), filepath.Join(c.outside, "moved")
				}
				c.approve = func(ctx context.Context, _ toolperm.ExactEffect, recheck func(context.Context) error) error {
					c.approvals++
					return recheck(ctx)
				}
				c.fill()
				check(c)
			})
		}
	}
}

func TestFolderWithADeniedFileStaysWhole(t *testing.T) {
	eachInside(t, func(c *insideCase) {
		c.rule("fs", c.in("deep/x/one.txt"), seam.PermissionDeny)
		c.refuses("a denied file")
	})
}

func TestFolderWithADeniedFolderStaysWhole(t *testing.T) {
	eachInside(t, func(c *insideCase) {
		c.rule("fs."+c.action, c.in("deep/x/secret"), seam.PermissionDeny)
		c.refuses("a denied folder")
	})
}

func TestFolderWithAnUnansweredAskStaysWhole(t *testing.T) {
	eachInside(t, func(c *insideCase) {
		c.rule("fs", c.in("deep/x/secret"), seam.PermissionAsk)
		c.refuses("an Ask nobody answered")
	})
}

// The yes for the folder counts for what the same rule covers in it, and for
// nothing another rule asks about.
func TestFolderGoesWithTheAnsweredAsk(t *testing.T) {
	eachInside(t, func(c *insideCase) {
		c.rule("fs", c.work, seam.PermissionAsk)
		c.rule("fs."+c.action, c.in("deep/x/secret"), seam.PermissionAsk)
		if result := c.run(); !result.IsError || c.asked != 1 {
			c.t.Fatalf("asked %d times: %s", c.asked, result.Content)
		}
		c.rules = c.rules[:len(c.rules)-1]
		c.rule("fs", c.in("deep/x/secret"), seam.PermissionAsk)
		c.goesThrough("the answered rule covers it")
	})
}

func TestFolderHonorsAMoreSpecificAllow(t *testing.T) {
	eachInside(t, func(c *insideCase) {
		c.rule("fs", c.in("deep/x/secret"), seam.PermissionDeny)
		c.rule("fs", c.in("deep/x/secret"), seam.PermissionAlwaysAllow)
		c.refuses("an Allow that is not more specific")
		c.rule("fs."+c.action, c.in("deep/x/secret/pub"), seam.PermissionAlwaysAllow)
		c.refuses("an Allow on only a part of the denied folder")
		c.rule("fs."+c.action, c.in("deep/x/secret"), seam.PermissionAlwaysAllow)
		if c.action == "move" { // what a move takes along can be read where it is put
			c.refuses("an Allow that is not for reading")
			c.rule("fs.read", c.in("deep/x/secret"), seam.PermissionAlwaysAllow)
		}
		c.goesThrough("a more specific Allow on the denied folder")
	})
}

func TestFolderIgnoresARuleForAnotherAgentOrAction(t *testing.T) {
	eachInside(t, func(c *insideCase) {
		c.rules = append(c.rules, seam.PermissionRule{Subject: "fs", Agent: "astra", Scope: "path:" + c.in("deep/x/secret"), Level: seam.PermissionDeny})
		for _, action := range []string{"write", "edit", "list", "search", map[string]string{"delete": "move", "move": "delete"}[c.action]} {
			c.rule("fs."+action, c.in("deep/x/one.txt"), seam.PermissionDeny)
		}
		c.rule("fs", c.in("deep/x/missing"), seam.PermissionDeny)
		c.goesThrough("no rule for this call")
	})
}

// Only the link goes with the folder, so it does not matter where it leads.
func TestFolderWithALinkIntoADeniedFolderGoes(t *testing.T) {
	eachInside(t, func(c *insideCase) {
		linkDir(c.t, c.at("other"), c.in("deep/to-denied"))
		linkDir(c.t, c.at("other/d"), c.in("deep/below-denied"))
		if err := os.Symlink(c.at("other/x.txt"), c.in("deep/file-link")); err != nil {
			c.t.Logf("no file symlinks here: %v", err)
		}
		c.rule("fs", c.at("other"), seam.PermissionDeny)
		// A rule about a file with two names makes the check look at every entry.
		writeFixtureFile(c.t, c.at("a/two.txt"), "two")
		if err := os.Link(c.at("a/two.txt"), c.at("a/names.txt")); err != nil {
			c.t.Fatal(err)
		}
		before := contentsOf(c.t, c.at("other"))
		c.goesThrough("links into a denied folder")
		c.fill()
		c.moved += "2"
		linkDir(c.t, c.at("other"), c.in("deep/to-denied"))
		c.rule("fs", c.at("a/two.txt"), seam.PermissionDeny)
		c.goesThrough("links into a denied folder, every entry looked at")
		if after := contentsOf(c.t, c.at("other")); after != before || !strings.Contains(after, otherBody) {
			c.t.Errorf("the denied folder changed:\n%s\nwas:\n%s", after, before)
		}
	})
}

func TestFolderWithALinkARuleNamesStaysWhole(t *testing.T) {
	eachInside(t, func(c *insideCase) {
		linkDir(c.t, c.at("other"), c.in("deep/link"))
		c.rule("fs", c.in("deep/link"), seam.PermissionDeny)
		c.refuses("a rule about the link itself")
		writeFixtureFile(c.t, c.at("a/two.txt"), "two")
		if err := os.Link(c.at("a/two.txt"), c.at("a/names.txt")); err != nil {
			c.t.Fatal(err)
		}
		c.rule("fs", c.at("a/two.txt"), seam.PermissionDeny)
		c.refuses("a rule about the link itself, every entry looked at")
	})
}

// A direct call judges a file by which file it is, whatever its name.
func TestFolderWithAnotherNameOfADeniedFileStaysWhole(t *testing.T) {
	eachInside(t, func(c *insideCase) {
		if err := os.Link(c.at("other/x.txt"), c.in("deep/x/second.txt")); err != nil {
			c.t.Fatal(err)
		}
		c.rule("fs", c.at("other/x.txt"), seam.PermissionDeny)
		c.refuses("a hard link to a denied file")
	})
}

// A rule made while the call waits counts: the check is repeated last.
func TestFolderIsCheckedAgainAfterTheApproval(t *testing.T) {
	eachInside(t, func(c *insideCase) {
		deny := func() { c.rule("fs", c.in("deep/x/one.txt"), seam.PermissionDeny) }
		if !strings.HasPrefix(c.work, c.outside) || c.action != "delete" {
			c.afterDecision = deny
			c.refuses("a rule made after the call was decided")
			return
		}
		c.approve = func(ctx context.Context, _ toolperm.ExactEffect, recheck func(context.Context) error) error {
			deny()
			return recheck(ctx)
		}
		c.refuses("a rule made while the operator was asked")
	})
}
