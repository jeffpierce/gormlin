package tools_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const closedBody = "CLOSED BYTES"

// unreadableCase is a project where a rule closes hold/private for reading.
type unreadableCase struct{ *decidedFixture }

func eachUnreadable(t *testing.T, check func(c *unreadableCase)) {
	t.Helper()
	for _, tier := range []seam.PermissionTier{seam.PermissionTierProject, seam.PermissionTierFull} {
		t.Run(string(tier), func(t *testing.T) {
			c := &unreadableCase{newDecidedFixture(t)}
			c.tier, c.agent = tier, "sandy"
			c.fill()
			check(c)
		})
	}
}

func (c *unreadableCase) fill() {
	c.t.Helper()
	c.must(os.RemoveAll(c.at("open")))
	writeFixtureFile(c.t, c.at("hold/private/secret.txt"), closedBody)
	writeFixtureFile(c.t, c.at("hold/plain.txt"), "plain")
	c.must(os.MkdirAll(c.at("open"), 0o755))
}

// takesOut are the calls that take the closed file along, and where it is then.
func takesOut() map[string]struct{ source, copied, at string } {
	return map[string]struct{ source, copied, at string }{
		"the file":        {"hold/private/secret.txt", "", "open/s.txt"},
		"a copy of it":    {"hold/private/secret.txt", "copy", "open/s.txt"},
		"the folder":      {"hold/private", "", "open/f/secret.txt"},
		"the folder over": {"hold", "", "open/f/private/secret.txt"},
	}
}

func (c *unreadableCase) take(source, copied, at string) (moved, read string) {
	c.t.Helper()
	to := at
	if strings.HasPrefix(at, "open/f/") {
		to = "open/f"
	}
	c.asked = 0
	moved = c.call("fs", map[string]any{"action": "move", "source": source, "destination": to, "copy": copied != ""}).Content
	asked := c.asked
	read = c.call("fs", map[string]any{"action": "read", "path": at}).Content
	c.asked = asked
	return moved, read
}

// staysClosed requires that nothing takes the closed file to where it is read.
func (c *unreadableCase) staysClosed(why, named string) {
	c.t.Helper()
	for name, call := range takesOut() {
		words := named
		if name == "the folder over" {
			words = insideWords
		}
		moved, read := c.take(call.source, call.copied, call.at)
		if strings.Contains(read, closedBody) || !strings.Contains(moved, words) || c.asked != 0 {
			c.t.Errorf("%s, %s: asked %d times: %s\nread: %s", why, name, c.asked, moved, read)
		}
		if body, _ := os.ReadFile(c.at("hold/private/secret.txt")); string(body) != closedBody {
			c.t.Errorf("%s, %s: the file is gone", why, name)
		}
		c.fill()
	}
}

func TestMoveTakesNothingOutOfAFolderClosedForReading(t *testing.T) {
	eachUnreadable(t, func(c *unreadableCase) {
		for _, subject := range []string{"fs.read", "fs"} {
			c.rules = nil
			c.rule(subject, c.at("hold/private"), seam.PermissionDeny)
			c.staysClosed(subject, "the operator's rule ["+subject+" |")
		}
		// What allows the move does not allow the reading.
		c.rule("fs.move", c.at("hold"), seam.PermissionAlwaysAllow)
		c.staysClosed("fs, but fs.move allowed", "the operator's rule [fs |")
		c.rules = []seam.PermissionRule{{Subject: "fs.read", Agent: "*", Scope: "*", Level: seam.PermissionDeny}}
		for _, copied := range []string{"", "copy"} {
			if moved, _ := c.take("hold/private/secret.txt", copied, "open/s.txt"); !strings.Contains(moved, "[fs.read |") {
				c.t.Errorf("nothing may be read: %s", moved)
			}
		}
		c.rule("fs.read", c.at("open"), seam.PermissionAlwaysAllow)
		c.rule("fs.read", c.at("hold/plain.txt"), seam.PermissionAlwaysAllow)
		for _, copied := range []string{"", "copy"} {
			if moved, read := c.take("hold/private/secret.txt", copied, "open/s.txt"); strings.Contains(read, closedBody) || !strings.Contains(moved, "[fs.read |") {
				c.t.Errorf("only one folder open: %s\nread: %s", moved, read)
			}
			c.fill()
		}
	})
}

// A rule on the file itself, which has another name in an open folder.
func TestMoveTakesNoUnreadableFileByAnotherName(t *testing.T) {
	eachUnreadable(t, func(c *unreadableCase) {
		c.rule("fs.read", c.at("hold/private/secret.txt"), seam.PermissionDeny)
		c.must(os.MkdirAll(c.at("names"), 0o755))
		c.must(os.Link(c.at("hold/private/secret.txt"), c.at("names/two.txt")))
		for source, at := range map[string]string{"names/two.txt": "open/s.txt", "names": "open/f/two.txt"} {
			if moved, read := c.take(source, "", at); strings.Contains(read, closedBody) || !strings.Contains(moved, "permission rule") && !strings.Contains(moved, "the operator's rule [") {
				c.t.Errorf("%s: %s\nread: %s", source, moved, read)
			}
		}
		if _, err := os.Stat(c.at("names/two.txt")); err != nil {
			c.t.Errorf("the second name moved: %v", err)
		}
	})
}

// One card answers for the move and the reading. Inside a folder an Ask counts
// as not allowed, as for everything else a folder takes along.
func TestMoveAsksOnceForWhatAsksToBeRead(t *testing.T) {
	eachUnreadable(t, func(c *unreadableCase) {
		for _, subject := range []string{"fs.read", "fs"} {
			c.rules = nil
			c.rule(subject, c.at("hold/private"), seam.PermissionAsk)
			for name, call := range takesOut() {
				moved, read := c.take(call.source, call.copied, call.at)
				if name == "the folder over" {
					if !strings.Contains(moved, insideWords) || c.asked != 0 || strings.Contains(read, closedBody) {
						c.t.Errorf("%s, %s: asked %d times: %s", subject, name, c.asked, moved)
					}
				} else if !strings.Contains(read, closedBody) || c.asked != 1 {
					c.t.Errorf("%s, %s: asked %d times: %s\nread: %s", subject, name, c.asked, moved, read)
				}
				c.fill()
			}
		}
	})
}

// A worker's checkout is judged as the operator's project.
func TestMoveInAWorkersCheckoutTakesNothingClosedForReading(t *testing.T) {
	eachUnreadable(t, func(c *unreadableCase) {
		operator := filepath.Join(filepath.Dir(c.project), "own", "operator")
		writeFixtureFile(c.t, filepath.Join(operator, "hold", "private", "secret.txt"), "operator's")
		c.astra("fs.read", filepath.Join(operator, "hold", "private"), seam.PermissionDeny)
		c.asWorker(operator, c.project)
		c.staysClosed("a worker", "permission")
	})
}

// Rules on other places change nothing, and neither does one on reading at the
// place a move puts something.
func TestMoveOfWhatMayBeReadGoes(t *testing.T) {
	eachUnreadable(t, func(c *unreadableCase) {
		c.rule("fs.read", c.at("hold/private"), seam.PermissionDeny)
		c.rules = append(c.rules, seam.PermissionRule{Subject: "fs.read", Agent: "sandy", Scope: "path:" + c.at("hold/private/free"), Level: seam.PermissionAlwaysAllow})
		writeFixtureFile(c.t, c.at("hold/private/free/x.txt"), "free")
		for _, call := range []struct{ from, to string }{{"hold/plain.txt", "open/p.txt"}, {"from", "open/from"},
			{"hold/private/free/x.txt", "open/x.txt"}, {"open/p.txt", "hold/private/p.txt"}} {
			result := c.call("fs", map[string]any{"action": "move", "source": call.from, "destination": call.to})
			if _, err := os.Stat(c.at(call.to)); err != nil || result.IsError || c.asked != 0 {
				c.t.Errorf("%s: asked %d times: %s", call.from, c.asked, result.Content)
			}
		}
	})
}

// Closing a file for reading does not close it for changes, but no answer to a
// change says what the file holds, and none puts its text elsewhere.
func TestChangeOfAnUnreadableFileDoesNotShowIt(t *testing.T) {
	eachUnreadable(t, func(c *unreadableCase) {
		c.rule("fs.read", c.at("hold/private"), seam.PermissionDeny)
		edit := func(search string) []any { return []any{map[string]any{"search": search, "replace": "x"}} }
		for name, args := range map[string]map[string]any{
			"edit without a match": {"action": "edit", "edits": edit("nothing like it")},
			"edit, wrong hash":     {"action": "edit", "edits": edit("C"), "hash": strings.Repeat("0", 64)},
			"edit, many matches":   {"action": "edit", "edits": edit("S")},
			"edit":                 {"action": "edit", "edits": edit("BYTES")},
			"write, wrong hash":    {"action": "write", "content": "new", "hash": strings.Repeat("0", 64)},
			"write, no overwrite":  {"action": "write", "content": "new", "overwrite": false},
			"append":               {"action": "write", "content": "+", "append": true},
			"write":                {"action": "write", "content": "new"},
		} {
			args["path"] = "hold/private/secret.txt"
			result := c.call("fs", args)
			c.t.Logf("%s: %s", name, result.Content)
			if strings.Contains(result.Content, "CLOSED") {
				c.t.Errorf("%s: %s", name, result.Content)
			}
			c.fill()
		}
	})
}
