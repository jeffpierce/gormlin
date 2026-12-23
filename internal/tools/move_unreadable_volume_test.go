package tools_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/pathid"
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
	if same, err := pathid.SameVolume(c.project, there); err != nil || same {
		c.t.Skipf("%s is on the same file system: %v", there, err)
	}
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

// Between file systems a move is a copy, of a link too. That is decided before
// a folder is made for it.
func TestMoveToAnotherVolumeTakesNothingUnreadable(t *testing.T) {
	c := &unreadableCase{newDecidedFixture(t)}
	c.tier, c.agent = seam.PermissionTierFull, "sandy"
	c.fill()
	there := c.onOtherVolume()
	closed := func(subject string) []seam.PermissionRule {
		return []seam.PermissionRule{{Subject: subject, Agent: "*", Scope: "path:" + c.at("hold/private"), Level: seam.PermissionDeny}}
	}
	for name, rules := range map[string][]seam.PermissionRule{"fs.read on *": star("fs.read", seam.PermissionDeny), "fs.read on the folder": closed("fs.read"),
		"fs on the folder": closed("fs"), "fs.move on the folder": closed("fs.move")} {
		c.rules, c.asked = rules, 0
		c.linkFile()
		before := contentsOf(t, c.project)
		for _, source := range []string{"hold/private/secret.txt", "from/way"} {
			for _, copied := range []bool{false, true} {
				result := c.call("fs", map[string]any{"action": "move", "source": source, "destination": filepath.Join(there, "made", "for", "it.txt"), "copy": copied})
				if left, _ := os.ReadDir(there); !result.IsError || !strings.Contains(result.Content, "the operator's rule ["+rules[0].Subject+" |") || len(left) != 0 || c.asked != 0 {
					t.Errorf("%s, %s, copy %t: %v is there, asked %d times: %s", name, source, copied, left, c.asked, result.Content)
				}
				_ = os.RemoveAll(filepath.Join(there, "made"))
			}
		}
		if after := contentsOf(t, c.project); after != before {
			t.Fatalf("%s: files changed:\n%s", name, after)
		}
	}
}

func TestMoveOfALinkToAnotherVolumeAsksOnce(t *testing.T) {
	c := &unreadableCase{newDecidedFixture(t)}
	c.tier, c.agent = seam.PermissionTierFull, "sandy"
	c.fill()
	there := c.onOtherVolume()
	for name, rules := range map[string][]seam.PermissionRule{"on *": star("fs.read", seam.PermissionAsk), "no rule": nil,
		"on the folder": {{Subject: "fs.read", Agent: "*", Scope: "path:" + c.at("hold/private"), Level: seam.PermissionAsk}}} {
		c.rules, c.asked = rules, 0
		c.linkFile()
		to := filepath.Join(there, "made", "it.txt")
		result := c.call("fs", map[string]any{"action": "move", "source": "from/way", "destination": to})
		if body, _ := os.ReadFile(to); result.IsError || string(body) != closedBody || c.asked != min(1, len(rules)) {
			t.Errorf("%s: asked %d times, %q arrived: %s", name, c.asked, body, result.Content)
		}
		c.must(os.RemoveAll(filepath.Join(there, "made")))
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
