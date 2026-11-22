package main

import (
	"github.com/jeffpierce/gormlin/internal/heartbeatruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// heartbeatTriggerReaders are the two heartbeat Config fields the MCP client
// answers: the listening state of one wanted resource, and the wanted set.
// A nil manager (no MCP client in this composition) turns both off.
func heartbeatTriggerReaders(clients *externalMCPClients) (func(server, uri string) (seam.MCPResourceSubscriptionState, bool), func([]seam.MCPResourceWant)) {
	if clients == nil || clients.manager == nil {
		return nil, nil
	}
	m := clients.manager
	subscriptions := func(server, uri string) (seam.MCPResourceSubscriptionState, bool) {
		for _, st := range m.ResourceSubscriptions() {
			if st.Server == server && st.URI == uri {
				return st, true
			}
		}
		return seam.MCPResourceSubscriptionState{}, false
	}
	return subscriptions, m.SetResourceWants
}

// attachHeartbeatTriggers points the MCP client's one resource-updated port
// at the heartbeat runtime.
func attachHeartbeatTriggers(clients *externalMCPClients, service *heartbeatruntime.Service) {
	if clients == nil || clients.manager == nil || service == nil {
		return
	}
	clients.manager.SetResourceUpdateSink(service.ResourceUpdated)
}
