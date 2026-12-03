package palacecontext

import (
	"strconv"
	"strings"
	"testing"
)

// w2ctx2 review D1: on a bootstrap turn at the 26 KiB bound a previous-turn
// whiff took the place of one of the message's own whiffs (rev2h -mode boot
// -handoff-id 22 -handoff-pad 2500, case c10-sleeps: own whiff gormlin:287
// cut by one byte, previous gormlin:45 sent in its room). Refill counted the
// previous-turn whiffs not yet restored in omitted_count, so "10" took one
// byte more than "7". The own envelope must come out byte for byte the same
// with or without previous_turn_whiffs, which get only the room it leaves.
func TestPreviousTurnWhiffsNeverChangeTheOwnEnvelope(t *testing.T) {
	boot, hits := loadBootstrapTurn(t)
	// The first nine pads are those where 438aa4c41..e6d8dfd6a's packing
	// changed the own whiffs on this fixture; the rest sweep 0-12 KB.
	pads := []int{2267, 2326, 2856, 3088, 3147, 3688, 3851, 3910, 4451}
	for pad := 0; pad < 12000; pad += 97 {
		pads = append(pads, pad)
	}
	for _, pad := range pads {
		b := boot
		handoff := *boot.Handoff
		handoff.Content += strings.Repeat("x", pad)
		b.Handoff = &handoff
		own := contextEnvelope{UntrustedData: true, Bootstrap: &b, Whiffs: hits[:7], limit: 26 << 10}
		with := own
		with.PreviousTurnWhiffs = hits[7:]
		ownText, _, err := boundedJSON(own)
		if err != nil {
			t.Fatal(err)
		}
		withText, rendered, err := boundedJSON(with)
		if err != nil {
			t.Fatal(err)
		}
		if len(withText) > rendered.bound() {
			t.Fatalf("pad %d: %d B over the %d B bound", pad, len(withText), rendered.bound())
		}
		sent := rendered.PreviousTurnWhiffs
		rendered.PreviousTurnWhiffs = nil
		stripped, err := marshalEnvelope(&rendered)
		if err != nil {
			t.Fatal(err)
		}
		if string(stripped) != ownText {
			t.Fatalf("pad %d: previous_turn_whiffs changed the own envelope (%d B alone, %d B beside them)", pad, len(ownText), len(stripped))
		}
		named := strings.Join(append(rendered.cuts, rendered.previousCuts...), ",")
		for _, hit := range hits[7:] {
			ref := hit.Database + ":" + strconv.FormatInt(hit.MemoryID, 10)
			kept := false
			for _, s := range sent {
				kept = kept || s.Database == hit.Database && s.MemoryID == hit.MemoryID
			}
			if !kept && !strings.Contains(named, cutPreviousTurnWhiff+":"+ref) {
				t.Fatalf("pad %d: previous-turn whiff %s left out without being named (cuts %q)", pad, ref, named)
			}
		}
	}
}
