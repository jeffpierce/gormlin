// W-native; no quarry provenance.
//
// access_aware.go is the ONE place that names the families allowed to mount on a
// face (docs/contracts/palace-face-access.md section 4, "Fail closed"). A family
// is on this list only when its handler builds a seam.PalaceAccessRequest from
// the decoded call and asks seam.AuthorizePalace before it calls any service
// method. A family that is not listed is refused at mount with a named cause in
// FaceState.Unavailable; it is never served ungated.
//
// Adding a family to a face therefore takes two deliberate edits: its mounter
// (families_mounters.go) and its entry here, after its handler asks the gate.
package toolface

import (
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/tools/palacebackup"
	"github.com/jeffpierce/gormlin/internal/tools/palacebootstrap"
	"github.com/jeffpierce/gormlin/internal/tools/palacecitations"
	"github.com/jeffpierce/gormlin/internal/tools/palacecrosslink"
	"github.com/jeffpierce/gormlin/internal/tools/palacegraph"
	"github.com/jeffpierce/gormlin/internal/tools/palaceindex"
	"github.com/jeffpierce/gormlin/internal/tools/palacemaintenance"
	"github.com/jeffpierce/gormlin/internal/tools/palacememory"
	"github.com/jeffpierce/gormlin/internal/tools/palacerecall"
	"github.com/jeffpierce/gormlin/internal/tools/palacesemantic"
	"github.com/jeffpierce/gormlin/internal/tools/palacesimilarity"
)

// accessAwareFamilies is the declaration. Keep it equal to the mounter table
// unless a family is deliberately withheld from faces.
var accessAwareFamilies = map[string]bool{
	palacememory.FamilyName:      true,
	palacegraph.FamilyName:       true,
	palacesemantic.FamilyName:    true,
	palaceindex.FamilyName:       true,
	palacecrosslink.FamilyName:   true,
	palacerecall.FamilyName:      true,
	palacemaintenance.FamilyName: true,
	palacesimilarity.FamilyName:  true,
	palacebackup.FamilyName:      true,
	palacecitations.FamilyName:   true,
	palacebootstrap.FamilyName:   true,
}

// IsAccessAware reports whether a family is declared to ask the face gate.
func IsAccessAware(family string) bool { return accessAwareFamilies[family] }

// AccessAwareFamilies returns the declared set, sorted.
func AccessAwareFamilies() []string {
	names := make([]string, 0, len(accessAwareFamilies))
	for name := range accessAwareFamilies {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// notAccessAwareCause is the Unavailable entry for a refused family.
func notAccessAwareCause(family string) string {
	return fmt.Sprintf("%s (refused: not declared access-aware, so it cannot be served on a face)", family)
}
