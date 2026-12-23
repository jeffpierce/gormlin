package tools_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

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

func takesFolder(path string) map[string]map[string]any {
	return map[string]map[string]any{
		"delete folder": {"action": "delete", "path": path, "recursive": true},
		"move folder":   {"action": "move", "source": path, "destination": "from/gone"},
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

func (c *linkCase) refusesLinkAndFolder(why, link, rule string) {
	c.t.Helper()
	c.refusesAll(why, "the operator's rule [", takesLink(link))
	c.refusesAll(why, rule, takesLink(link))
	if folder := filepath.Dir(link); folder != "." {
		c.refusesAll(why, insideWords, takesFolder(folder))
	}
}

func TestDeniedPathKeepsTheLinksItGoesThrough(t *testing.T) {
	eachLinkCase(t, func(c *linkCase) {
		for why, rule := range map[string]string{"through the link": "hold/current/private", "the link itself": "hold/current",
			"a path that does not exist yet": "hold/current/later/x.txt"} {
			c.rules = nil
			c.rule("fs", c.at(rule), seam.PermissionDeny)
			c.refusesLinkAndFolder(why, "hold/current", filepath.FromSlash(rule))
		}
	})
}

// The rule still names the path when the link leads to nothing for now.
func TestDeniedPathKeepsALinkThatLeadsNowhere(t *testing.T) {
	eachLinkCase(t, func(c *linkCase) {
		c.rule("fs", c.at("hold/current/private"), seam.PermissionDeny)
		c.must(os.Rename(c.at("v1"), c.at("v2")))
		calls := takesFolder("hold")
		calls["delete"] = takesLink("hold/current")["delete"]
		c.refusesAll("leads nowhere", "", calls)
	})
}

func TestDeniedPathKeepsEveryLinkOfAChain(t *testing.T) {
	eachLinkCase(t, func(c *linkCase) {
		writeFixtureFile(t, c.at("ways/plain.txt"), "plain")
		c.must(c.link(c.at("v1"), c.at("ways/second")))
		c.must(c.link(c.at("ways/second"), c.at("first")))
		c.rule("fs", c.at("first/private"), seam.PermissionDeny)
		c.refusesLinkAndFolder("the first link", "first", filepath.FromSlash("first/private"))
		c.refusesLinkAndFolder("the second link", "ways/second", filepath.FromSlash("first/private"))
	})
}

// One card for the link itself. Inside a folder an Ask counts as not allowed,
// as for everything else a folder takes along.
func TestAskOnAPathThroughALinkIsAskedAboutTheLink(t *testing.T) {
	eachLinkCase(t, func(c *linkCase) {
		for _, rule := range []string{"hold/current/private", "hold/current"} {
			c.rules = nil
			c.rule("fs", c.at(rule), seam.PermissionAsk)
			c.refusesAll("ask", insideWords, takesFolder("hold"))
			for name, args := range takesLink("hold/current") {
				c.asked = 0
				c.goes(name+", asked for "+rule, "hold/current", args)
				if c.asked != 1 {
					c.t.Errorf("%s: asked %d times for %s", name, c.asked, rule)
				}
			}
		}
	})
}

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

// Only the link goes, so where it leads does not matter when no rule needs it.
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

// An Always allow says yes to its own place only. Through a link it opens
// nothing, and one on where the link lies does not answer for a rule that
// protects what the link leads to.
func TestAlwaysAllowThroughALinkOpensNothing(t *testing.T) {
	eachLinkCase(t, func(c *linkCase) {
		for name, args := range takesLink("hold/current") {
			action := "fs." + args["action"].(string)
			calls := map[string]map[string]any{name: args}
			c.rules = nil
			c.rule("fs", c.at("hold"), seam.PermissionDeny)
			c.rule(action, c.at("hold/current/private"), seam.PermissionAlwaysAllow)
			c.refusesAll("an Always allow through the link", "the operator's rule [", calls)
			c.rules = nil
			c.rule("fs", c.at("hold/current/private"), seam.PermissionDeny)
			c.rule(action, c.at("hold"), seam.PermissionAlwaysAllow)
			c.refusesAll("an Always allow on the folder of the link", "the operator's rule [", calls)
		}
		// An Always allow that names a path in a denied folder does not hold the link.
		c.rules = nil
		c.rule("fs", c.at("v1"), seam.PermissionDeny)
		c.rule("fs", c.at("hold/current/private"), seam.PermissionAlwaysAllow)
		c.rule("fs", c.at("hold/current"), seam.PermissionAlwaysAllow)
		if result := c.call("fs", takesFolder("hold")["delete folder"]); result.IsError {
			c.t.Errorf("only an Always allow goes through the link: %s", result.Content)
		}
	})
}

// A rule for another agent says nothing about the call.
func TestLinkGoesWhenTheRuleIsAboutSomethingElse(t *testing.T) {
	eachLinkCase(t, func(c *linkCase) {
		c.rules = []seam.PermissionRule{{Subject: "fs", Agent: "astra", Scope: "path:" + c.at("hold/current/private"), Level: seam.PermissionDeny}}
		c.rules = append(c.rules, seam.PermissionRule{Subject: "fs.read", Agent: "astra", Scope: "path:" + c.at("hold/current"), Level: seam.PermissionAsk})
		if result := c.call("fs", takesLink("hold/current")["delete"]); result.IsError || c.asked != 0 {
			c.t.Error(result.Content, c.asked)
		}
	})
}

// A worker's checkout is judged as the operator's project: the links on the way
// to what a rule names there are kept in the checkout, and in the project.
func TestDeniedPathKeepsTheLinkInAWorkersCheckout(t *testing.T) {
	eachLinkCase(t, func(c *linkCase) {
		operator := filepath.Join(filepath.Dir(c.project), "own", "operator")
		writeFixtureFile(c.t, filepath.Join(operator, "v1", "private", "x.txt"), "operator's")
		writeFixtureFile(c.t, filepath.Join(operator, "hold", "plain.txt"), "plain")
		c.must(c.link(filepath.Join(operator, "v1"), filepath.Join(operator, "hold", "current")))
		c.must(c.link(c.at("v1"), c.at("loose")))
		c.astra("fs", filepath.Join(operator, "hold", "current", "private"), seam.PermissionDeny)
		c.asWorker(operator, c.project)
		refused := takesLink("hold/current")
		c.refusesAll("in the checkout", "", refused)
		c.refusesAll("in the checkout", insideWords, takesFolder("hold"))
		if c.tier == seam.PermissionTierFull {
			c.refusesAll("in the operator's project", "", takesLink(filepath.Join(operator, "hold", "current")))
			c.refusesAll("in the operator's project", insideWords, takesFolder(filepath.Join(operator, "hold")))
		}
		if result := c.call("fs", takesLink("loose")["delete"]); result.IsError {
			c.t.Errorf("a link no rule goes through: %s", result.Content)
		}
		c.must(os.Remove(filepath.Join(operator, "hold", "current")))
		c.refusesAll("the operator's project does not have the link", "", refused)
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
