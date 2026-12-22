package credentialpaths

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func boundaryFixture(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"project/real", "project/vendor", "outside", "added/private"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(dir)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// Commands get the Deny rules the file tools get, by the same choice of rule.
func TestProjectBoundaryFollowsDenyRules(t *testing.T) {
	base := boundaryFixture(t)
	project, added := filepath.Join(base, "project"), filepath.Join(base, "added")
	rule := func(agent, subject, path string, level seam.PermissionLevel) seam.PermissionRule {
		return seam.PermissionRule{Agent: agent, Subject: subject, Scope: "path:" + path, Level: level}
	}
	real, vendor := filepath.Join(project, "real"), filepath.Join(project, "vendor")
	boundary, err := ProjectBoundary(project, []seam.PermissionRule{
		rule("*", "fs.read", added, seam.PermissionAlwaysAllow),
		rule("*", "fs.read", filepath.Join(added, "private"), seam.PermissionDeny),
		rule("*", "fs", real, seam.PermissionDeny),
		rule("agent:test", "fs.read", real, seam.PermissionAlwaysAllow), // the more exact rule wins
		rule("agent:test", "fs.edit", vendor, seam.PermissionDeny),
		rule("agent:other", "*", project, seam.PermissionDeny),
		rule("*", "browser", project, seam.PermissionDeny),
		rule("*", "fs.read", vendor, seam.PermissionAsk),
	}, "agent:test", Sources{})
	if err != nil {
		t.Fatal(err)
	}
	var denied []string
	for _, place := range boundary.Denied {
		if place.Class == seam.ProjectDeniedByRule {
			denied = append(denied, place.Path)
		}
	}
	if !slices.Equal(denied, []string{filepath.Join(added, "private")}) || !slices.Equal(boundary.Added, []string{added}) {
		t.Errorf("denied %v, added %v", denied, boundary.Added)
	}
	slices.Sort(boundary.NoWrite)
	if !slices.Equal(boundary.NoWrite, []string{real, vendor}) {
		t.Errorf("not written: %v", boundary.NoWrite)
	}
	if boundary, err = ProjectBoundary(project, []seam.PermissionRule{rule("*", "fs.write", base, seam.PermissionDeny)}, "agent:test", Sources{}); err != nil || !slices.Equal(boundary.NoWrite, []string{project}) {
		t.Errorf("a rule above the project: %+v %v", boundary, err)
	}
}

// A link in the project on the way to a protected place could be pointed
// elsewhere by a command, so the project is refused with the link's name.
func TestProjectBoundaryRefusesLinksOnTheWayToAProtectedPlace(t *testing.T) {
	base := boundaryFixture(t)
	project := filepath.Join(base, "project")
	link := func(target, name string) string {
		if err := os.Symlink(target, name); err != nil {
			t.Skip(err)
		}
		return name
	}
	inside := link(filepath.Join(project, "real"), filepath.Join(project, "cfg"))
	leaving := link(filepath.Join(base, "outside"), filepath.Join(project, "away"))
	dangling := link(filepath.Join(base, "nowhere"), filepath.Join(project, "later"))
	around := link(inside, filepath.Join(base, "around"))
	toProject := link(project, filepath.Join(base, "alias"))
	for place, wanted := range map[string]string{
		filepath.Join(inside, "sa.json"):                         inside,
		filepath.Join(leaving, "sa.json"):                        leaving,
		filepath.Join(dangling, "sa.json"):                       dangling,
		filepath.Join(around, "sa.json"):                         inside,
		filepath.Join(toProject, "cfg", "sa.json"):               inside,
		filepath.Join(toProject, "real", "sa.json"):              "",
		filepath.Join(project, "real", "not", "there", "x.json"): "",
	} {
		_, err := ProjectBoundary(project, nil, "agent:test", Sources{EnrolledFiles: func() ([]string, error) { return []string{place}, nil }})
		if (err != nil) != (wanted != "") || err != nil && !strings.Contains(err.Error(), wanted) {
			t.Errorf("%s: %v, want the link %q", place, err, wanted)
		}
	}
	// Where nothing is written no link can be pointed elsewhere.
	if _, err := ProjectBoundary(project, nil, "agent:test", Sources{ProgramDir: project, EnrolledFiles: func() ([]string, error) {
		return []string{filepath.Join(inside, "sa.json")}, nil
	}}); err != nil {
		t.Errorf("a project that is only read: %v", err)
	}
}
