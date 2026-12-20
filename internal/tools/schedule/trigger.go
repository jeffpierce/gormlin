package schedule

import (
	"errors"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// triggerGiven is whether the call names any trigger_* argument.
func (p request) triggerGiven() bool {
	return p.TriggerServer != nil || p.TriggerURI != nil || p.TriggerSelector != nil ||
		p.TriggerMinGapSeconds != nil || p.TriggerWhileBusy != nil
}

// triggerFrom builds the trigger timing a create or update asks for. saved is
// the schedule's current trigger on update (nil on create or for a clock
// schedule); arguments the call leaves out keep its values, and a new trigger
// starts from the contract defaults (5 second gap, drop while busy).
//
// The fields set decide the kind: trigger_server with trigger_uri is an
// mcp_resource trigger; trigger_uri with trigger_selector and no server is a
// browser_tab trigger watching that page's element. Both at once is refused.
func triggerFrom(p request, saved *seam.HeartbeatTrigger) (*seam.HeartbeatTrigger, error) {
	if p.IntervalSeconds != nil || p.Cron != nil {
		return nil, errors.New("timing is exactly one of interval_seconds, cron, or a trigger (trigger_server + trigger_uri for an MCP resource, or trigger_uri + trigger_selector for a browser tab)")
	}
	t := seam.HeartbeatTrigger{Kind: seam.HeartbeatTriggerMCPResource, MinGapSeconds: seam.HeartbeatTriggerDefaultMinGapSeconds, WhileBusy: seam.HeartbeatWhileBusyDrop}
	if saved != nil {
		t = *saved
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
	// Naming one of the two kind fields switches the kind and clears the other
	// (a schedule has one kind); naming both with values is refused.
	server, selector := strings.TrimSpace(t.Server), strings.TrimSpace(t.Selector)
	if p.TriggerServer != nil {
		server = strings.TrimSpace(*p.TriggerServer)
	}
	if p.TriggerSelector != nil {
		selector = strings.TrimSpace(*p.TriggerSelector)
	}
	if p.TriggerServer != nil && p.TriggerSelector != nil && server != "" && selector != "" {
		return nil, errors.New("a trigger is either mcp_resource (trigger_server + trigger_uri) or browser_tab (trigger_uri + trigger_selector), not both")
	}
	switch {
	case p.TriggerSelector != nil && selector != "":
		t.Kind, t.Server, t.Selector = seam.HeartbeatTriggerBrowserTab, "", selector
	case p.TriggerServer != nil && server != "":
		t.Kind, t.Server, t.Selector = seam.HeartbeatTriggerMCPResource, server, ""
	case p.TriggerSelector != nil || p.TriggerServer != nil:
		// A named kind field that is empty leaves no kind at all; let the
		// checks below say what is missing.
		t.Kind, t.Server, t.Selector = "", server, selector
	default:
		// Neither kind field named: a saved trigger keeps its kind and fields.
		t.Server, t.Selector = server, selector
		if saved == nil {
			t.Kind = ""
		}
	}
	switch {
	case t.Kind == "":
		return nil, errors.New("a trigger needs trigger_server with trigger_uri (an MCP resource), or trigger_uri with trigger_selector (a browser tab)")
	case t.URI == "":
		return nil, errors.New("a trigger needs trigger_uri (a resource uri, or the page URL for a browser_tab trigger)")
	case t.Kind == seam.HeartbeatTriggerMCPResource && server == "":
		return nil, errors.New("an mcp_resource trigger needs trigger_server")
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
	Kind          string `json:"kind"`
	Server        string `json:"server,omitempty"`
	URI           string `json:"uri"`
	Selector      string `json:"selector,omitempty"`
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
	v := &triggerView{Kind: string(s.Trigger.Kind), Server: s.Trigger.Server, URI: s.Trigger.URI, Selector: s.Trigger.Selector, MinGapSeconds: s.Trigger.MinGapSeconds, WhileBusy: busy}
	if s.Listening != nil {
		v.Listening, v.ListeningCause = s.Listening.State, s.Listening.Cause
	}
	return v
}
