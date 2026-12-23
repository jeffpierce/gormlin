package tools_test

import (
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Another file system inside the project, and no rule at all: what the link
// leads to is not the project's, so it is not copied in, and no folder is made.
func TestMoveOfALinkOutOfTheProjectToAnotherVolumeMakesNoFolder(t *testing.T) {
	c := &unreadableCase{newDecidedFixture(t)}
	c.tier, c.agent, c.rules = seam.PermissionTierProject, "sandy", nil
	c.fill()
	there := c.onOtherVolume()
	if err := syscall.Mount(there, c.at("open"), "", syscall.MS_BIND, ""); err != nil {
		t.Skipf("no mount: %v", err)
	}
	t.Cleanup(func() { _ = syscall.Unmount(c.at("open"), 0) })
	c.must(os.Symlink(c.outside+"/x.txt", c.at("from/way")))
	result := c.call("fs", map[string]any{"action": "move", "source": "from/way", "destination": "open/made/it.txt"})
	if left, _ := os.ReadDir(there); !result.IsError || !strings.Contains(result.Content, "outside") || len(left) != 0 {
		t.Errorf("%v is there: %s", left, result.Content)
	}
}
