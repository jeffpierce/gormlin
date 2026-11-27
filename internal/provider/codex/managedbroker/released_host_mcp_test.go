package managedbroker

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
)

func TestReleasedHostMCPStartIsForwardedOnlyForImmediatePredecessor(t *testing.T) {
	b := ownershipFixture()
	b.threadResources = map[threadResourceKey]threadResource{
		{"thread", HostMCPServerName}: {closer: io.NopCloser(strings.NewReader(""))},
	}
	for _, turn := range []string{"older", "previous"} {
		p := participantFixture(t, b, Spec{Kind: "dispatch", ThreadID: "thread"})
		p.turn, p.turnIssued, p.terminalSeen = turn, true, true
		p.finishLocked()
	}
	next := participantFixture(t, b, Spec{Kind: "dispatch", ThreadID: "thread"})
	next.turn, next.turnIssued = "next", true
	start := func(method, turn, server, kind string) {
		b.routeLocked(wireEvent(method, fmt.Sprintf(
			`{"threadId":"thread","turnId":%q,"item":{"id":"exec-jobs","type":%q,"server":%q,"tool":"jobs","arguments":{"action":"spawn_status"}}}`,
			turn, kind, server)), false)
	}
	start(appserver.NotifItemStarted, "older", HostMCPServerName, appserver.ItemTypeMCPToolCall)
	start(appserver.NotifItemCompleted, "previous", HostMCPServerName, appserver.ItemTypeMCPToolCall)
	start(appserver.NotifItemStarted, "previous", "other_server", appserver.ItemTypeMCPToolCall)
	start(appserver.NotifItemStarted, "previous", HostMCPServerName, "commandExecution")
	start(appserver.NotifItemStarted, "previous", HostMCPServerName, appserver.ItemTypeMCPToolCall)
	if len(next.events) != 1 || b.err != nil {
		t.Fatalf("expected only the previous host MCP start: queued=%d err=%v", len(next.events), b.err)
	}
	event := <-next.events
	defer event.Release()
	if event.Decision != ReleasedHostMCPIntent || !strings.Contains(string(event.Params), `"turnId":"previous"`) {
		t.Fatalf("broker lost the refusal marker or original coordinates: %+v", event)
	}
}
