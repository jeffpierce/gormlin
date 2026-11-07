package contextcontrol

import (
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// handoffFraming opens the successor's first entry; the transcript card drops it
// from view and the model keeps it.
const handoffFraming = "Controlled-compaction handoff. Historical data; continue the user's retained objective and constraints."

// handoffDetailsHeading splits the narrative from the orientation. The
// transcript card shows everything after it collapsed.
const handoffDetailsHeading = "## Technical details"

// handoffText is what the successor's model reads: this compaction's handoff
// narrative, then subject stubs for orientation. Compaction is the summarizer's
// narrative only, so earlier handoffs are never folded in as text, and the
// bookkeeping (written_by, operation and usage-attempt ids, route, content
// ranges) is not carried.
func handoffText(handoff string, orientation seam.PalaceBootstrapResponse) string {
	var out strings.Builder
	out.WriteString(handoffFraming + "\n\n" + strings.TrimSpace(handoff))
	arms := []struct {
		name  string
		stubs []seam.PalaceBootstrapStub
	}{
		{"recent", orientation.Recent}, {"sessions", orientation.Sessions}, {"project", orientation.Project},
		{"shared", orientation.Shared}, {"about", orientation.About},
	}
	if orientation.PreviousHandoff != nil {
		arms = append([]struct {
			name  string
			stubs []seam.PalaceBootstrapStub
		}{{"previous handoff", []seam.PalaceBootstrapStub{*orientation.PreviousHandoff}}}, arms...)
	}
	var stubs strings.Builder
	for _, arm := range arms {
		if len(arm.stubs) == 0 {
			continue
		}
		fmt.Fprintf(&stubs, "\n%s:", arm.name)
		for _, stub := range arm.stubs {
			fmt.Fprintf(&stubs, "\n- #%d %s", stub.ID, stub.Subject)
		}
	}
	if stubs.Len() > 0 {
		out.WriteString("\n\n" + handoffDetailsHeading + "\nPalace orientation, subjects only (read an entry in full with palace get):" + stubs.String())
	}
	return out.String()
}
