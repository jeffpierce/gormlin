package codex

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"hash"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type assistantReportItem struct {
	deltaHash  hash.Hash
	deltaBytes int
	sawDelta   bool
	completed  bool
	phaseFinal bool
}

type assistantReportTracker struct {
	items             map[string]*assistantReportItem
	finalIDs          []string
	assistantSeen     bool
	completedSeen     bool
	phaseUnrecognized bool
	finalSeen         bool
	finalBroken       bool
	failureReason     string
}

type completedAssistantMessage struct {
	id, text string
	phase    string
	streamed bool
}

func newAssistantReportTracker() assistantReportTracker {
	return assistantReportTracker{items: make(map[string]*assistantReportItem)}
}

func (t *assistantReportTracker) observeDelta(id, delta string) {
	if id == "" {
		return
	}
	t.assistantSeen = true
	item := t.item(id)
	item.sawDelta = true
	if item.completed {
		if item.phaseFinal {
			t.breakFinal("final_body_mismatch")
		}
		return
	}
	item.deltaBytes += len(delta)
	_, _ = item.deltaHash.Write([]byte(delta))
}

func (t *assistantReportTracker) complete(raw json.RawMessage) (*completedAssistantMessage, bool) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, false
	}
	var kind, id, text string
	if json.Unmarshal(fields["type"], &kind) != nil || kind != "agentMessage" ||
		json.Unmarshal(fields["id"], &id) != nil || id == "" ||
		json.Unmarshal(fields["text"], &text) != nil {
		return nil, false
	}
	state := t.item(id)
	if state.completed {
		if state.phaseFinal {
			t.breakFinal("final_body_mismatch")
		}
		return nil, false
	}
	state.completed = true
	t.assistantSeen, t.completedSeen = true, true
	phase := ""
	var observedPhase string
	if json.Unmarshal(fields["phase"], &observedPhase) == nil &&
		(observedPhase == "commentary" || observedPhase == "partial_answer" || observedPhase == "final_answer") {
		phase = observedPhase
	} else {
		t.phaseUnrecognized = true
	}
	message := &completedAssistantMessage{id: id, text: text, phase: phase, streamed: state.sawDelta}
	state.phaseFinal = phase == "final_answer"
	if !state.sawDelta {
		return message, true
	}
	if phase != "final_answer" {
		return nil, true
	}
	t.finalSeen = true
	if exactAssistantText(state, text) {
		t.finalIDs = append(t.finalIDs, id)
	} else {
		t.breakFinal("final_body_mismatch")
	}
	return message, true
}

func (t *assistantReportTracker) emitted(message completedAssistantMessage) {
	if message.phase != "final_answer" {
		return
	}
	t.finalSeen = true
	t.finalIDs = append(t.finalIDs, message.id)
}

func (t *assistantReportTracker) decision() (*seam.AssistantReportReference, string) {
	if t.finalSeen && !t.finalBroken && len(t.finalIDs) > 0 {
		ids := append([]string(nil), t.finalIDs...)
		return &seam.AssistantReportReference{Kind: seam.AssistantReportProviderItems, ProviderItemIDs: ids}, "final_answer_completed"
	}
	if t.failureReason != "" {
		return nil, t.failureReason
	}
	if t.finalSeen {
		return nil, "final_answer_incomplete"
	}
	if t.phaseUnrecognized {
		return nil, "phase_unavailable"
	}
	if t.assistantSeen && !t.completedSeen {
		return nil, "final_answer_incomplete"
	}
	if t.assistantSeen {
		return nil, "final_answer_not_observed"
	}
	return nil, "no_assistant_item_observed"
}

func (t *assistantReportTracker) breakFinal(reason string) {
	t.finalBroken = true
	if t.failureReason == "" {
		t.failureReason = reason
	}
}

func (t *assistantReportTracker) item(id string) *assistantReportItem {
	if t.items == nil {
		t.items = make(map[string]*assistantReportItem)
	}
	item := t.items[id]
	if item == nil {
		item = &assistantReportItem{deltaHash: sha256.New()}
		t.items[id] = item
	}
	return item
}

func exactAssistantText(item *assistantReportItem, text string) bool {
	want := sha256.Sum256([]byte(text))
	return item.sawDelta && item.deltaBytes == len(text) && bytes.Equal(item.deltaHash.Sum(nil), want[:])
}
