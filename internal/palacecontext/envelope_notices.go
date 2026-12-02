package palacecontext

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// marshalEnvelope is the one way the envelope becomes wire text: it settles
// the role statuses against what the envelope holds right now, so every size
// check measures the notices that will actually be sent.
func marshalEnvelope(data *contextEnvelope) ([]byte, error) {
	settleRoles(data)
	return json.Marshal(*data)
}

// settleRoles rebuilds each role's status from the bootstrap's own and the
// envelope's current records:
//   - a cut handoff: the handoff role says available=false and names it, so
//     the model knows which id to read (w2fix review a2: it got no handoff,
//     no notice, and available=true).
//   - a deduped stub: the role that lost its copy says where it is listed,
//     only while that copy is in the envelope and the notice was not itself
//     cut (dropOne). An id whose kept copy was cut is not mentioned; it is
//     counted in omitted_count and named on the prepared line like any cut.
func settleRoles(data *contextEnvelope) {
	notes, boot := data.notes, data.Bootstrap
	if notes == nil || boot == nil {
		return
	}
	roles := append([]seam.PalaceBootstrapRoleStatus(nil), notes.roles...)
	for i := range roles {
		var parts []string
		if roles[i].Notice != "" {
			parts = append(parts, roles[i].Notice)
		}
		if roles[i].Role == "handoff" && notes.handoff != "" && boot.Handoff == nil {
			roles[i].Available = false
			parts = append(parts, "the handoff "+cutHandoff+":"+notes.handoff+" was read but cut for size ("+
				cutCauseFor(data.bound())+"); read it by id with palace memory get")
		}
		parts = append(parts, listedElsewhere(data, roles[i].Role)...)
		roles[i].Notice = strings.Join(parts, "; ")
	}
	boot.Roles = roles
}

// listedElsewhere is the role's "listed under" notices, one per kept arm.
func listedElsewhere(data *contextEnvelope, role string) []string {
	var out []string
	byArm := map[string][]string{}
	var arms []string
	for _, d := range data.notes.dedupes {
		if d.role != role || slices.Contains(data.noticesCut, d.arm) || !armHolds(data.Bootstrap, d.keptArm, d.id) {
			continue
		}
		if _, ok := byArm[d.keptArm]; !ok {
			arms = append(arms, d.keptArm)
		}
		byArm[d.keptArm] = append(byArm[d.keptArm], strconv.FormatInt(d.id, 10))
	}
	for _, arm := range arms {
		_, database := stubArm(data.Bootstrap, arm)
		out = append(out, "entries "+strings.Join(byArm[arm], ", ")+" of "+database+" are listed under "+arm+", not repeated here")
	}
	return out
}

// noticeLive reports whether arm's dedupe notice is on the wire now, so
// cutting it would shrink the envelope.
func noticeLive(data *contextEnvelope, arm string) bool {
	if data.notes == nil || slices.Contains(data.noticesCut, arm) {
		return false
	}
	for _, d := range data.notes.dedupes {
		if d.arm == arm && armHolds(data.Bootstrap, d.keptArm, d.id) {
			return true
		}
	}
	return false
}

func armHolds(boot *seam.PalaceBootstrapResponse, arm string, id int64) bool {
	rows, _ := stubArm(boot, arm)
	return slices.ContainsFunc(*rows, func(stub seam.PalaceBootstrapStub) bool { return stub.ID == id })
}
