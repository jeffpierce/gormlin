package tools_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// onOtherVolume is a new folder on another file system than the project, which
// GORMLIN_TEST_OTHER_VOLUME can name.
func (c *unreadableCase) onOtherVolume() string {
	c.t.Helper()
	at := os.Getenv("GORMLIN_TEST_OTHER_VOLUME")
	if at == "" {
		at = "/dev/shm"
	}
	there, err := os.MkdirTemp(at, "gormlin-takes-*")
	if err != nil {
		c.t.Skipf("no second file system: %v", err)
	}
	c.t.Cleanup(func() { os.RemoveAll(there) })
	return there
}

func (c *unreadableCase) linkFile() {
	c.t.Helper()
	if !c.hasFileLinks() {
		c.t.Skip("no file symlinks here")
	}
	_ = os.Remove(c.at("from/way"))
	c.must(os.Symlink(c.at("hold/private/secret.txt"), c.at("from/way")))
}

func star(subject string, level seam.PermissionLevel) []seam.PermissionRule {
	return []seam.PermissionRule{{Subject: subject, Agent: "*", Scope: "*", Level: level}}
}

// Between file systems a move is a copy, of a link too.
func TestMoveToAnotherVolumeTakesNothingUnreadable(t *testing.T) {
	c := &unreadableCase{newDecidedFixture(t)}
	c.tier, c.agent = seam.PermissionTierFull, "sandy"
	c.fill()
	there := c.onOtherVolume()
	closed := func(subject string) []seam.PermissionRule {
		return []seam.PermissionRule{{Subject: subject, Agent: "*", Scope: "path:" + c.at("hold/private"), Level: seam.PermissionDeny}}
	}
	for name, rules := range map[string][]seam.PermissionRule{"fs.read on *": star("fs.read", seam.PermissionDeny), "fs.read on the folder": closed("fs.read"),
		"fs on the folder": closed("fs")} {
		c.rules, c.asked = rules, 0
		c.linkFile()
		before := contentsOf(t, c.project)
		for _, source := range []string{"hold/private/secret.txt", "from/way"} {
			for _, copied := range []bool{false, true} {
				result := c.call("fs", map[string]any{"action": "move", "source": source, "destination": filepath.Join(there, "made", "for", "it.txt"), "copy": copied})
				if _, err := os.Stat(filepath.Join(there, "made", "for", "it.txt")); !result.IsError || !strings.Contains(result.Content, "the operator's ") || !os.IsNotExist(err) || c.asked != 0 {
					t.Errorf("%s, %s, copy %t: asked %d times, %v: %s", name, source, copied, c.asked, err, result.Content)
				}
				_ = os.RemoveAll(filepath.Join(there, "made"))
			}
		}
		if after := contentsOf(t, c.project); after != before {
			t.Fatalf("%s: files changed:\n%s", name, after)
		}
	}
}

// On one volume a link moves as a link: it takes nothing along, and what it
// leads to can be read no more than before.
func TestMoveOfALinkOnOneVolumeTakesNothingAlong(t *testing.T) {
	eachUnreadable(t, func(c *unreadableCase) {
		c.rules = star("fs.read", seam.PermissionDeny)
		c.linkFile()
		moved, read := c.take("from/way", "", "open/s.txt")
		if target, err := os.Readlink(c.at("open/s.txt")); err != nil || target != c.at("hold/private/secret.txt") || strings.Contains(read, closedBody) {
			c.t.Errorf("%s\n%q %v\nread: %s", moved, target, err, read)
		}
		if moved, _ = c.take("hold/private/secret.txt", "", "open/plain.txt"); !strings.Contains(moved, "the operator's rule [fs.read | * | *]") {
			c.t.Errorf("a plain file: %s", moved)
		}
	})
}
