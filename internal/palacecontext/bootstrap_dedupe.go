package palacecontext

import (
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// stubRoles are the stub arms in wire order with the role each is read for.
var stubRoles = []struct{ arm, role string }{{"recent", "personal"}, {"sessions", "sessions"},
	{"project", "project"}, {"shared", "shared"}, {"about", "about"}}

// dedupeBootstrapStubs sends a stub once when two roles read the same database:
// the earlier role in wire order keeps it, and the later role's status notice
// says which of its ids are listed under the earlier one. With project and
// shared both routed to gormlin, gormlin:300-302 went to the model twice while
// prime:619-624 were cut for size (w2fix review D3). It works on fresh slices,
// never on the arrays the bootstrap service returned, and names each removed
// copy as "<arm>:<database>:<id>=<kept arm>".
func dedupeBootstrapStubs(boot *seam.PalaceBootstrapResponse) []string {
	if boot == nil {
		return nil
	}
	keptIn := map[string]string{}
	var named []string
	for _, entry := range stubRoles {
		rows, database := stubArm(boot, entry.arm)
		kept := make([]seam.PalaceBootstrapStub, 0, len(*rows))
		var repeated []string
		owner := ""
		for _, stub := range *rows {
			key := database + "\x00" + strconv.FormatInt(stub.ID, 10)
			if first, seen := keptIn[key]; seen {
				owner = first
				repeated = append(repeated, strconv.FormatInt(stub.ID, 10))
				named = append(named, entry.arm+":"+database+":"+strconv.FormatInt(stub.ID, 10)+"="+first)
				continue
			}
			keptIn[key] = entry.arm
			kept = append(kept, stub)
		}
		if len(repeated) == 0 {
			continue
		}
		*rows = kept
		notice := "entries " + strings.Join(repeated, ", ") + " of " + database + " are listed under " + owner + ", not repeated here"
		boot.Roles = append([]seam.PalaceBootstrapRoleStatus(nil), boot.Roles...)
		for i := range boot.Roles {
			if boot.Roles[i].Role == entry.role {
				if boot.Roles[i].Notice != "" {
					notice = boot.Roles[i].Notice + "; " + notice
				}
				boot.Roles[i].Notice = notice
			}
		}
	}
	return named
}
