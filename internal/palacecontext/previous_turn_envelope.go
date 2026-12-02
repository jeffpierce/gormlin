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

// cutPreviousTurnStatus names the previous query's status and cause left out
// for the envelope's bound: "previous_turn_whiff_status:<status>".
const cutPreviousTurnStatus = "previous_turn_whiff_status"

// addPreviousTurnStatus adds the previous-turn query's failure status and
// cause to the packed own envelope only if it still fits its bound with
// them, and otherwise names the cut. Telling the model the embedder is down
// is worth a line but never one of the message's own records: before
// w2ctx2 a4 'degraded' + 'previous_turn_segmentation_degraded' rode in the
// own whiff_status and whiff_cause and could cut a stub at the bound.
func addPreviousTurnStatus(text string, data contextEnvelope, status, cause string) (string, contextEnvelope, error) {
	if status == "" {
		return text, data, nil
	}
	trial := cloneEnvelope(data)
	trial.PreviousTurnWhiffStatus, trial.PreviousTurnWhiffCause = status, cause
	raw, err := marshalEnvelope(&trial)
	if err != nil {
		return "", data, err
	}
	if len(raw) <= trial.bound() {
		return string(raw), trial, nil
	}
	data.cuts = append([]string{cutPreviousTurnStatus + ":" + status}, data.cuts...)
	return text, data, nil
}

// previousTurnCutCause is why capPreviousTurnWhiffs cut a hit.
func previousTurnCutCause() string {
	return "previous_turn_whiffs_over_" + strconv.Itoa(previousTurnWhiffMaxBytes>>10) + "KiB"
}

// capPreviousTurnWhiffs drops previous-turn whiffs, lowest-admitted first,
// until their JSON fits previousTurnWhiffMaxBytes, and names each one. These
// cuts are final. Like every previous-turn cut they leave omitted_count and
// whiffs_truncated alone: those describe the message's own records, and a
// previous-turn cut changing their bytes is what let it displace an own
// whiff (w2ctx2 review D1). The cuts are named on the prepared line.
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
	}
}

// addPreviousTurnWhiffs adds previous-turn whiffs, in admission order, to
// the packed own envelope (text, data), each only if the envelope still fits
// its bound with it. Nothing already in the envelope moves or changes; each
// hit left out is named in cuts, ahead of the own cuts since these are the
// first records given up.
func addPreviousTurnWhiffs(text string, data contextEnvelope, previous modelWhiffHits) (string, contextEnvelope, error) {
	var cut []string
	for _, hit := range previous {
		trial := cloneEnvelope(data)
		trial.PreviousTurnWhiffs = append(trial.PreviousTurnWhiffs, hit)
		raw, err := marshalEnvelope(&trial)
		if err != nil {
			return "", data, err
		}
		if len(raw) <= trial.bound() {
			text, data = string(raw), trial
			continue
		}
		cut = append(cut, cutPreviousTurnWhiff+":"+hit.Database+":"+strconv.FormatInt(hit.MemoryID, 10))
	}
	if len(cut) > 0 {
		data.cuts = append(cut, data.cuts...)
	}
	return text, data, nil
}
