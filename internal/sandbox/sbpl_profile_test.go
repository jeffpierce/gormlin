package sandbox

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestProjectSeatbeltProfile(t *testing.T) {
	launch := launchSpec{workspace: "/project", temp: "/private/temp", cache: "/cache", project: &projectLaunch{
		readOnly: []projectMount{{real: "/added"}, {real: "/usr/lib"}},
		denied:   []seam.ProjectDeniedPath{{Path: `/project/auth"file`, Class: "cloud_credentials"}},
	}}
	profile := sbplProfile(launch)
	readDeny := strings.Index(profile, "(deny file-read* file-map-executable)")
	readGrant := strings.Index(profile, "(allow file-read* file-map-executable ")
	writeGrant := strings.Index(profile, "(allow file-write* ")
	credentialDeny := strings.Index(profile, `(deny file-read* file-write* file-map-executable (subpath "/project/auth\"file"))`)
	if !(readDeny >= 0 && readDeny < readGrant && readGrant < writeGrant && writeGrant < credentialDeny) {
		t.Fatalf("Project rules out of order:\n%s", profile)
	}
	for _, root := range []string{"/project", "/private/temp", "/cache", "/added", "/usr/lib"} {
		if !strings.Contains(profile[readGrant:writeGrant], "(subpath "+sbplQuote(root)+")") {
			t.Errorf("missing read grant %q", root)
		}
	}
	for _, root := range []string{"/", "/added", "/usr/lib"} {
		if strings.Contains(profile[writeGrant:credentialDeny], "(subpath "+sbplQuote(root)+")") {
			t.Errorf("unexpected write grant %q", root)
		}
	}
}
