package managedbroker

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
)

// ReleasedHostMCPIntent is a broker decision carried beside the untouched
// provider payload. It lets the successor answer the HTTP request with a denial.
const ReleasedHostMCPIntent = "released_turn_host_mcp_intent"

func (b *broker) routeReleasedHostMCPStartLocked(owner *Participant, event managedprocess.Event, ids eventIdentity) bool {
	if event.Method != appserver.NotifItemStarted || event.Request || event.Reply != nil ||
		owner.spec.Kind != "dispatch" || !owner.turnIssued || owner.turn == "" || owner.turn == ids.TurnID ||
		owner.closing || owner.released || owner.terminalSeen || owner.failure != nil {
		return false
	}
	resource := b.threadResources[threadResourceKey{ids.ThreadID, HostMCPServerName}]
	if resource.previousTurn != ids.TurnID {
		return false
	}
	var p struct {
		ThreadID string `json:"threadId"`
		TurnID   string `json:"turnId"`
		Item     struct {
			ID     string `json:"id"`
			Type   string `json:"type"`
			Server string `json:"server"`
			Tool   string `json:"tool"`
		} `json:"item"`
	}
	if json.Unmarshal(event.Params, &p) != nil || p.ThreadID != ids.ThreadID || p.TurnID != ids.TurnID ||
		p.Item.Type != appserver.ItemTypeMCPToolCall ||
		p.Item.Server != HostMCPServerName || !identifier(p.Item.ID) || !identifier(p.Item.Tool) {
		return false
	}
	copyEvent, ok := event.Clone()
	if !ok {
		b.failLocked(failure("event_lease_released"))
		return true
	}
	copyEvent.Decision = ReleasedHostMCPIntent
	b.record(owner, "released_host_mcp_intent_forwarded", ReleasedHostMCPIntent,
		"old_turn_id", ids.TurnID, "new_turn_id", owner.turn, "item_id", p.Item.ID, "tool", p.Item.Tool)
	b.deliverLocked(owner, copyEvent)
	return true
}
