package fs

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRuledWalkSkipsDanglingLink(t *testing.T) {
	s := newSwapFixture(t)
	s.needFileLinks()
	s.linkFile("absent.txt", "x/d/gone.txt")
	s.rule("fs", "x/d/closed.txt", seam.PermissionDeny)
	s.linkFile("absent.txt", "x/d/closed.txt")
	for action, pattern := range map[string]string{"list": "**/*", "search": "needle"} {
		result := s.call(seam.PermissionTierFull, map[string]any{"action": action, "directory": "x", "pattern": pattern})

		if strings.Contains(result.Content, "gone.txt") != (action == "search") || strings.Contains(result.Content, "closed.txt") || !strings.Contains(result.Content, "keep.txt") {
			t.Errorf("%s: %s", action, result.Content)
		}
	}
}
