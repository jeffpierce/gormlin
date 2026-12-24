package tools_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// linkCase is a project where current leads to v1, a rule names a path through
// it, and a call takes the link away. hold is the folder that holds the link.
type linkCase struct {
	*decidedFixture
	link func(target, path string) error
}

func eachLinkCase(t *testing.T, check func(c *linkCase)) {
	t.Helper()
	for _, tier := range []seam.PermissionTier{seam.PermissionTierProject, seam.PermissionTierFull} {
		for kind, link := range linkKinds(t) {
			t.Run(string(tier)+"/"+kind, func(t *testing.T) {
				c := &linkCase{decidedFixture: newDecidedFixture(t), link: link}
				c.tier, c.agent = tier, "sandy"
				writeFixtureFile(t, c.at("v1/private/x.txt"), "protected")
				writeFixtureFile(t, c.at("hold/plain.txt"), "plain")
				c.must(link(c.at("v1"), c.at("hold/current")))
				check(c)
			})
		}
	}
}

// takesLink are the calls that take the link at path away, or put something in
// its place.
func takesLink(path string) map[string]map[string]any {
	return map[string]map[string]any{
		"delete":    {"action": "delete", "path": path},
		"move":      {"action": "move", "source": path, "destination": "from/gone"},
		"move over": {"action": "move", "source": "from/s.txt", "destination": path, "overwrite": true},
	}
}

// refusesAll requires that no call changes anything or asks, and that the
// refusal does not say where a link leads. named is what it has to say.
func (c *linkCase) refusesAll(why, named string, calls map[string]map[string]any) {
	c.t.Helper()
	for name, args := range calls {
		before := c.everything()
		c.asked = 0
		result := c.call("fs", args)
		if after := c.everything(); after != before {
			c.t.Fatalf("%s, %s: files changed:\n%s\nwas:\n%s", why, name, after, before)
		}
		if !result.IsError || !strings.Contains(result.Content, named) || strings.Contains(result.Content, "v1") || c.asked != 0 {
			c.t.Errorf("%s, %s: asked %d times: %s", why, name, c.asked, result.Content)
		}
	}
}

// everything is contentsOf with where each link leads.
func (c *linkCase) everything() string {
	var links strings.Builder
	for _, path := range []string{"hold/current", "mid", "loose", "from/gone"} {
		target, _ := os.Readlink(c.at(path))
		links.WriteString(path + " -> " + target + "\n")
	}
	return links.String() + contentsOf(c.t, filepath.Dir(c.project))
}

const insideWords = "The operator's permission rules protect something inside this folder."

// goes requires that the call takes the link away and leaves what it leads to.
// It puts the link back.
func (c *linkCase) goes(why, link string, args map[string]any) {
	c.t.Helper()
	target, err := os.Readlink(c.at(link))
	c.must(err)
	if result := c.call("fs", args); result.IsError {
		c.t.Errorf("%s: %s", why, result.Content)
	}
	if target, err := os.Readlink(c.at(link)); err == nil {
		c.t.Errorf("%s: the link is still there, to %s", why, target)
	}
	if body, err := os.ReadFile(c.at("v1/private/x.txt")); string(body) != "protected" {
		c.t.Errorf("%s: what the link led to holds %q %v", why, body, err)
	}
	for _, path := range []string{link, "from/gone"} {
		if err := os.Remove(c.at(path)); err != nil && !os.IsNotExist(err) {
			c.t.Fatal(err)
		}
	}
	c.must(c.link(target, c.at(link)))
	writeFixtureFile(c.t, c.at("from/s.txt"), "source inside")
}

// A rule on a path through a link holds for the folder the link led to when the
// rule was saved, also once the link is gone and the rules are saved again.
func TestRuleHoldsWhenItsLinkIsGone(t *testing.T) {
	eachLinkCase(t, func(c *linkCase) {
		save := func() {
			c.t.Helper()
			saved, err := config.ApplyAlwaysAllow(seam.SecurityConfig{Permissions: c.rules}, seam.AlwaysAllowEdit{Stands: func([]seam.PermissionRule) bool { return true }})
			c.must(err)
			c.rules = saved.Permissions
		}
		c.rule("fs.read", c.at("hold/current/private"), seam.PermissionDeny)
		save()
		for name, args := range takesLink("hold/current") {
			c.goes(name, "hold/current", args)
		}
		if result := c.call("fs", takesLink("hold/current")["delete"]); result.IsError || c.asked != 0 {
			c.t.Fatalf("asked %d times: %s", c.asked, result.Content)
		}
		for range 2 {
			if result := c.call("fs", map[string]any{"action": "read", "path": "v1/private/x.txt"}); !result.IsError {
				c.t.Errorf("the closed file was read: %s", result.Content)
			}
			save()
		}
	})
}

// Only the link goes, so where it leads does not matter.
func TestLinkIntoADeniedFolderCanGo(t *testing.T) {
	eachLinkCase(t, func(c *linkCase) {
		c.must(c.link(c.at("v1"), c.at("loose")))
		for _, denied := range []string{"v1", "v1/private", "hold/current/private"} {
			c.rules = nil
			c.rule("fs", c.at(denied), seam.PermissionDeny)
			for name, args := range takesLink("loose") {
				c.goes(name+", denied "+denied, "loose", args)
			}
		}
	})
}

func TestLinkInADeniedFolderStays(t *testing.T) {
	eachLinkCase(t, func(c *linkCase) {
		c.rule("fs", c.at("hold"), seam.PermissionDeny)
		c.refusesAll("the link lies in the denied folder", "the operator's rule [", takesLink("hold/current"))
		if runtime.GOOS == "windows" { // a rule that names the link itself, in other letters
			c.rule("fs.delete", strings.ToUpper(c.at("hold/current")), seam.PermissionAlwaysAllow)
			c.goes("an Always allow on the link", "hold/current", takesLink("hold/current")["delete"])
		}
	})
}

// A file link moved to another file system would become a copy of what it leads
// to; see TestRuledMoveOfALinkAcrossFileSystems. In one file system it moves,
// and leads to a file the agent may still not read.
func TestFileLinkIntoADeniedFolderMovesAsALink(t *testing.T) {
	eachLinkCase(t, func(c *linkCase) {
		if !c.hasFileLinks() {
			c.t.Skip("no file symlinks here")
		}
		c.must(os.Symlink(c.at("v1/private/x.txt"), c.at("loose")))
		c.rule("fs", c.at("v1"), seam.PermissionDeny)
		if result := c.call("fs", takesLink("loose")["move"]); result.IsError {
			c.t.Fatal(result.Content)
		}
		if target, err := os.Readlink(c.at("from/gone")); target != c.at("v1/private/x.txt") {
			c.t.Errorf("it arrived as %q %v", target, err)
		}
		if result := c.call("fs", map[string]any{"action": "read", "path": "from/gone"}); !result.IsError {
			c.t.Errorf("the denied file was read: %s", result.Content)
		}
	})
}
