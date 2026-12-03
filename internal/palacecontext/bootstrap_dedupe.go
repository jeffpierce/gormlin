package palacecontext

import (
	"strconv"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// stubRoles are the stub arms in wire order with the role each is read for.
var stubRoles = []struct{ arm, role string }{{"recent", "personal"}, {"sessions", "sessions"},
	{"project", "project"}, {"shared", "shared"}, {"about", "about"}}

// stubDedupe is one stub a role repeated from another and was sent once: arm
// (read for role) lost its copy of id to keptArm.
type stubDedupe struct {
	arm, role, keptArm string
	id                 int64
}

// bootstrapNotes is what prepareBootstrap fixed once per turn. settleRoles
// rebuilds every role's status from it and the envelope's state at render
// time, so no notice can outlive the record it speaks about. It is never
// written after prepareBootstrap, so clones share it.
type bootstrapNotes struct {
	roles   []seam.PalaceBootstrapRoleStatus // as the bootstrap service returned them
	dedupes []stubDedupe
	handoff string // "<database>:<id>" of the handoff read; "" when none
}

// prepareBootstrap readies the bootstrap for the envelope on fresh slices,
// never the arrays the bootstrap service returned:
//   - every stub, and the previous handoff's stub, loses written_by
//     (jeff:218: session-start context was ~23 KB, so turn 1 sent 0 whiffs);
//     the handoff itself keeps it. It returns how many it dropped.
//   - a stub two roles read from the same database is sent once, under the
//     role cut LAST (stubDropOrder). w2fix review a2 D3: it was kept under
//     project, which is cut before shared, so an ~8 KB handoff left
//     gormlin:300-302 nowhere while shared's notice still pointed at project.
//     Each removed copy is named "<arm>:<database>:<id>=<kept arm>".
func prepareBootstrap(data *contextEnvelope) (deduped []string, writtenByDropped int) {
	if data.Bootstrap == nil {
		return nil, 0
	}
	boot := *data.Bootstrap
	data.Bootstrap = &boot
	notes := &bootstrapNotes{roles: append([]seam.PalaceBootstrapRoleStatus(nil), boot.Roles...)}
	for _, entry := range stubRoles {
		rows, _ := stubArm(&boot, entry.arm)
		trimmed := make([]seam.PalaceBootstrapStub, len(*rows))
		for i, stub := range *rows {
			if stub.WrittenBy != nil {
				stub.WrittenBy = nil
				writtenByDropped++
			}
			trimmed[i] = stub
		}
		*rows = trimmed
	}
	if boot.PreviousHandoff != nil {
		previous := *boot.PreviousHandoff
		if previous.WrittenBy != nil {
			previous.WrittenBy = nil
			writtenByDropped++
		}
		boot.PreviousHandoff = &previous
	}
	if boot.Handoff != nil {
		notes.handoff = boot.Scope.Handoff + ":" + strconv.FormatInt(boot.Handoff.ID, 10)
	}
	keptIn := map[string]string{}
	for i := len(stubDropOrder) - 1; i >= 0; i-- {
		arm := stubDropOrder[i]
		rows, database := stubArm(&boot, arm)
		kept := (*rows)[:0]
		for _, stub := range *rows {
			key := database + "\x00" + strconv.FormatInt(stub.ID, 10)
			if first, seen := keptIn[key]; seen {
				notes.dedupes = append(notes.dedupes, stubDedupe{arm: arm, role: roleOf(arm), keptArm: first, id: stub.ID})
				deduped = append(deduped, arm+":"+database+":"+strconv.FormatInt(stub.ID, 10)+"="+first)
				continue
			}
			keptIn[key] = arm
			kept = append(kept, stub)
		}
		*rows = kept
	}
	data.notes = notes
	return deduped, writtenByDropped
}

func roleOf(arm string) string {
	for _, entry := range stubRoles {
		if entry.arm == arm {
			return entry.role
		}
	}
	return arm
}
