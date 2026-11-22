package schedule

import (
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// triggerGiven is whether the call names any trigger_* argument.
func (p request) triggerGiven() bool {
	return p.TriggerServer != nil || p.TriggerURI != nil || p.TriggerMinGapSeconds != nil || p.TriggerWhileBusy != nil
}

// triggerFrom builds the trigger timing a create or update asks for. saved is
// the schedule's current trigger on update (nil on create or for a clock
// schedule); arguments the call leaves out keep its values, and a new trigger
// starts from the contract defaults (5 second gap, drop while busy).
func triggerFrom(p request, saved *seam.HeartbeatTrigger) (*seam.HeartbeatTrigger, error) {
	if p.IntervalSeconds != nil || p.Cron != nil {
		return nil, errors.New("timing is exactly one of interval_seconds, cron, or trigger_server with trigger_uri")
	}
	t := seam.HeartbeatTrigger{Kind: seam.HeartbeatTriggerMCPResource, MinGapSeconds: seam.HeartbeatTriggerDefaultMinGapSeconds, WhileBusy: seam.HeartbeatWhileBusyDrop}
	if saved != nil {
		t = *saved
	}
	if p.TriggerServer != nil {
		t.Server = *p.TriggerServer
	}
	if p.TriggerURI != nil {
		t.URI = *p.TriggerURI
	}
	if p.TriggerMinGapSeconds != nil {
		t.MinGapSeconds = *p.TriggerMinGapSeconds
	}
	if p.TriggerWhileBusy != nil {
		t.WhileBusy = seam.HeartbeatWhileBusy(*p.TriggerWhileBusy)
	}
	switch {
	case t.Server == "" || t.URI == "":
		return nil, errors.New("a trigger needs both trigger_server and trigger_uri")
	case t.MinGapSeconds < 0 || t.MinGapSeconds > seam.HeartbeatTriggerMaxMinGapSeconds:
		return nil, fmt.Errorf("trigger_min_gap_seconds must be from 0 to %d", seam.HeartbeatTriggerMaxMinGapSeconds)
	case t.WhileBusy != "" && t.WhileBusy != seam.HeartbeatWhileBusyDrop && t.WhileBusy != seam.HeartbeatWhileBusyHold:
		return nil, errors.New(`trigger_while_busy must be "drop" or "hold"`)
	}
	return &t, nil
}

// triggerView is a trigger schedule's timing and listening state as the
// agent reads it in list and in create/update results.
type triggerView struct {
	Server        string `json:"server"`
	URI           string `json:"uri"`
	MinGapSeconds int64  `json:"min_gap_seconds"`
	WhileBusy     string `json:"while_busy"`
	// Listening is the MCP client's account: listening, requested or
	// not_listening (with listening_cause). Absent when the host did not report one.
	Listening      string `json:"listening,omitempty"`
	ListeningCause string `json:"listening_cause,omitempty"`
}

func triggerViewOf(s seam.HeartbeatSchedule) *triggerView {
	if s.Trigger == nil {
		return nil
	}
	busy := string(s.Trigger.WhileBusy)
	if busy == "" {
		busy = string(seam.HeartbeatWhileBusyDrop)
	}
	v := &triggerView{Server: s.Trigger.Server, URI: s.Trigger.URI, MinGapSeconds: s.Trigger.MinGapSeconds, WhileBusy: busy}
	if s.Listening != nil {
		v.Listening, v.ListeningCause = s.Listening.State, s.Listening.Cause
	}
	return v
}
