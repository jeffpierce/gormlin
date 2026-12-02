package palacecontext

import (
	"encoding/json"
	"strconv"
)

// previousTurnWhiffMaxBytes is previous_turn_whiffs' own byte budget inside
// the envelope: the JSON of the list may not exceed it, whatever room the
// rest of the envelope leaves. A whiff hit renders at ~400-900 B (a 280-rune
// snippet, its subject and arm), so the share's whiffContextMaxHits fit and
// an unusually long one is cut instead of taking room the message's own
// whiffs, the handoff or the stubs would use.
const previousTurnWhiffMaxBytes = 3 << 10

// cutPreviousTurnWhiff names a previous-turn whiff left out, either over its
// own byte budget (previousCuts) or for the envelope's bound (cuts).
const cutPreviousTurnWhiff = "previous_turn_whiff"

// previousTurnCutCause is why capPreviousTurnWhiffs cut a hit.
func previousTurnCutCause() string {
	return "previous_turn_whiffs_over_" + strconv.Itoa(previousTurnWhiffMaxBytes>>10) + "KiB"
}

// capPreviousTurnWhiffs drops previous-turn whiffs, lowest-admitted first,
// until their JSON fits previousTurnWhiffMaxBytes, and names each one. These
// cuts are final: refill restores only what the envelope's bound cut.
func capPreviousTurnWhiffs(data *contextEnvelope) {
	for len(data.PreviousTurnWhiffs) > 0 {
		raw, err := json.Marshal(data.PreviousTurnWhiffs)
		if err == nil && len(raw) <= previousTurnWhiffMaxBytes {
			return
		}
		n := len(data.PreviousTurnWhiffs)
		last := data.PreviousTurnWhiffs[n-1]
		data.PreviousTurnWhiffs = data.PreviousTurnWhiffs[:n-1]
		data.previousCuts = append(data.previousCuts, cutPreviousTurnWhiff+":"+last.Database+":"+strconv.FormatInt(last.MemoryID, 10))
		data.WhiffsTruncated = true
		data.OmittedCount++
	}
}
