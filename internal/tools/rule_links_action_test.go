package tools_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A rule needs the links on its path whatever action it names: a call that takes
// one away is not of that action, and would still end the rule.
func TestRuleOnAnotherActionKeepsItsLinks(t *testing.T) {
	eachLinkCase(t, func(c *linkCase) {
		c.must(c.link(c.at("v1"), c.at("loose")))
		for _, subject := range []string{"fs.read", "fs.search", "exec"} {
			for _, rule := range []string{"hold/current/private", "hold/current"} {
				c.rules = nil
				c.rule(subject, c.at(rule), seam.PermissionDeny)
				c.refusesLinkAndFolder(subject, "hold/current", filepath.FromSlash(rule))
			}
			// A link no rule goes through goes as before, and so does a file.
			for name, args := range takesLink("loose") {
				c.goes(subject+", "+name, "loose", args)
			}
			for _, args := range []map[string]any{{"action": "move", "source": "hold/plain.txt", "destination": "from/plain.txt"},
				{"action": "delete", "path": "from/plain.txt"}, {"action": "delete", "path": "a", "recursive": true}} {
				if result := c.call("fs", args); result.IsError || c.asked != 0 {
					c.t.Errorf("%s: %v asked %d times: %s", subject, args, c.asked, result.Content)
				}
			}
			writeFixtureFile(c.t, c.at("hold/plain.txt"), "plain")
			writeFixtureFile(c.t, c.at("a/x.txt"), "decided inside")
		}
	})
}

// What the operator allowed for the call's own action does not answer for the
// rule: with the link gone the folder could be read without a question.
func TestAllowForTheCallDoesNotAnswerForARuleOnAnotherAction(t *testing.T) {
	eachLinkCase(t, func(c *linkCase) {
		for level, asked := range map[seam.PermissionLevel]int{seam.PermissionDeny: 0, seam.PermissionAsk: 1} {
			c.rules = nil
			c.rule("fs.read", c.at("hold/current/private"), level)
			for _, action := range []string{"fs.delete", "fs.move"} {
				c.rule(action, c.at("hold/current/private"), seam.PermissionAlwaysAllow)
				c.rule(action, c.at("hold"), seam.PermissionAlwaysAllow)
			}
			c.refusesAll("folder", insideWords, takesFolder("hold"))
			if level == seam.PermissionDeny {
				c.refusesAll("deny", "the operator's rule [", takesLink("hold/current"))
				continue
			}
			for name, args := range takesLink("hold/current") {
				c.asked = 0
				if c.goes(name, "hold/current", args); c.asked != asked {
					c.t.Errorf("%s: asked %d times", name, c.asked)
				}
			}
		}
	})
}

// An Always allow that outranks the rule for this agent, on the rule's own
// action, leaves nothing to protect.
func TestRuleThatDoesNotBindTheAgentKeepsNoLink(t *testing.T) {
	eachLinkCase(t, func(c *linkCase) {
		c.rule("fs.read", c.at("hold/current/private"), seam.PermissionDeny)
		c.rules = append(c.rules, seam.PermissionRule{Subject: "fs.read", Agent: "sandy", Scope: "path:" + c.at("hold/current/private"), Level: seam.PermissionAlwaysAllow})
		for name, args := range takesLink("hold/current") {
			c.goes(name, "hold/current", args)
		}
	})
}

// The rule names the operator's project, and only the checkout has the link.
func TestReadRuleKeepsTheLinkInAWorkersCheckout(t *testing.T) {
	eachLinkCase(t, func(c *linkCase) {
		operator := filepath.Join(filepath.Dir(c.project), "own", "operator")
		writeFixtureFile(c.t, filepath.Join(operator, "hold", "plain.txt"), "plain")
		for _, level := range []seam.PermissionLevel{seam.PermissionAsk, seam.PermissionDeny} {
			c.rules = nil
			c.astra("fs.read", filepath.Join(operator, "hold", "current", "private"), level)
			c.asWorker(operator, c.project)
			c.refusesAll("in the checkout", insideWords, takesFolder("hold"))
			if level == seam.PermissionDeny {
				c.refusesAll("in the checkout", "needs this link", takesLink("hold/current"))
				continue
			}
			for name, args := range takesLink("hold/current") {
				c.asked = 0
				if c.goes(name, "hold/current", args); c.asked != 1 {
					c.t.Errorf("%s: asked %d times", name, c.asked)
				}
			}
		}
		c.must(os.Remove(c.at("hold/plain.txt")))
	})
}
