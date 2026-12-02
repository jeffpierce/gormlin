package palacecontext

import (
	"slices"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// stubDropOrder is the order dropOne empties the bootstrap stub arms, each
// from its last row.
var stubDropOrder = []string{"recent", "project", "sessions", "about", "shared"}

// stubArm is one stub arm of boot and the database it was read from.
func stubArm(boot *seam.PalaceBootstrapResponse, arm string) (*[]seam.PalaceBootstrapStub, string) {
	switch arm {
	case "recent":
		return &boot.Recent, boot.Scope.Personal
	case "project":
		return &boot.Project, boot.Scope.Project
	case "sessions":
		return &boot.Sessions, boot.Scope.Sessions
	case "about":
		return &boot.About, boot.Scope.About
	default:
		return &boot.Shared, boot.Scope.Shared
	}
}

// envelopeCut is one record dropOne left out, kept so refill can put it back.
// Exactly one of whiff, stub, notice (arm's dedupe notice), previous and
// handoff is set; previousTurn marks a whiff from previous_turn_whiffs.
type envelopeCut struct {
	name         string
	whiff        *palace.WhiffRenderedHit
	previousTurn bool
	arm          string
	stub         *seam.PalaceBootstrapStub
	notice       bool
	previous     *seam.PalaceBootstrapStub
	handoff      *seam.PalaceBootstrapHandoff
}

// restore puts the record back where it was. Records are restored in the
// reverse of the order they were dropped, so each arm keeps its order.
func (c envelopeCut) restore(data *contextEnvelope) {
	switch {
	case c.whiff != nil && c.previousTurn:
		data.PreviousTurnWhiffs = append(data.PreviousTurnWhiffs, *c.whiff)
	case c.whiff != nil:
		data.Whiffs = append(data.Whiffs, *c.whiff)
	case c.stub != nil:
		rows, _ := stubArm(data.Bootstrap, c.arm)
		*rows = append(*rows, *c.stub)
	case c.notice:
		data.noticesCut = slices.DeleteFunc(data.noticesCut, func(arm string) bool { return arm == c.arm })
	case c.previous != nil:
		data.Bootstrap.PreviousHandoff = c.previous
	case c.handoff != nil:
		data.Bootstrap.Handoff = c.handoff
	}
}

// refill puts dropped records back, most important first (the handoff, the
// previous handoff, the stubs, the message's whiffs in admission order, then
// the previous turn's), each one that
// still fits beside what is already back. dropOne cuts one record at a time
// from the least important, so once a large record goes - a handoff over the
// bound - everything cut before it was cut for nothing: w2fix review D1 saw a
// 20,000 B handoff leave 1,486 B of roles with ~14.5 KB free. Only the records
// still out are named as cuts.
func refill(text string, data contextEnvelope, dropped []envelopeCut, truncatedIn bool) (string, contextEnvelope, error) {
	if len(dropped) == 0 {
		return text, data, nil
	}
	back := make([]bool, len(dropped))
	restored := false
	for i := len(dropped) - 1; i >= 0; i-- {
		trial := cloneEnvelope(data)
		dropped[i].restore(&trial)
		if !dropped[i].notice {
			trial.OmittedCount--
		}
		raw, err := marshalEnvelope(&trial)
		if err != nil {
			return "", data, err
		}
		if len(raw) <= trial.bound() {
			text, data, back[i], restored = string(raw), trial, true, true
		}
	}
	if !restored {
		return text, data, nil
	}
	data.cuts = data.cuts[:0]
	whiffOut := false
	for i, cut := range dropped {
		if !back[i] {
			data.cuts = append(data.cuts, cut.name)
			whiffOut = whiffOut || cut.whiff != nil
		}
	}
	if data.WhiffsTruncated && !truncatedIn && !whiffOut && len(data.previousCuts) == 0 {
		// Every whiff cut for size came back; dropping the flag only shrinks.
		data.WhiffsTruncated = false
		raw, err := marshalEnvelope(&data)
		if err != nil {
			return "", data, err
		}
		text = string(raw)
	}
	return text, data, nil
}
