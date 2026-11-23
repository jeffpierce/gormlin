package mcpclient

import (
	"context"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// What the page reads as MCP status (a server's state, cause, tool/prompt/resource
// counts, subscriptions listening) is owned here, and a change to any of it
// is pushed as seam.StateTopicMCPStatus. A push carries no data: the page
// re-reads Status. Every push is made after the manager's or session's lock is
// released, and the sink never blocks (seam.StateChangeSink).

// statusSink is the one receiver of status pushes. Nothing is pushed before one
// is installed; nobody is viewing yet.
type statusSink struct {
	mu   sync.Mutex
	sink seam.StateChangeSink
}

// SetStateChangeSink installs the sink the bridge hands every state source
// (internal/bridge/state_fanout.go BindSources).
func (m *Manager) SetStateChangeSink(sink seam.StateChangeSink) {
	m.status.mu.Lock()
	m.status.sink = sink
	m.status.mu.Unlock()
	m.log.Info("mcp client status sink set", "module", "mcp.client", "receipt", true, "topic", seam.StateTopicMCPStatus, "installed", sink != nil)
}

// statusMoved pushes mcp.status. server is "" when the change spans servers.
func (m *Manager) statusMoved(server, cause string) {
	m.status.mu.Lock()
	sink := m.status.sink
	m.status.mu.Unlock()
	if sink != nil {
		sink.Changed(seam.StateTopicMCPStatus, seam.StateScopeGlobal, 0)
	}
	m.log.Debug("mcp client status pushed", "module", "mcp.client", "topic", seam.StateTopicMCPStatus, "server", server,
		"cause", cause, "sink_installed", sink != nil)
}

// moveFn reports that one server's status moved, with the cause. A session
// built without a manager (a test) has none; calling a nil moveFn does nothing.
type moveFn func(cause string)

func (f moveFn) note(cause string) {
	if f != nil {
		f(cause)
	}
}

// mover binds a session's changes to its server's name.
func (d requestDeps) mover(server string) moveFn {
	if d.moved == nil {
		return nil
	}
	return func(cause string) { d.moved(server, cause) }
}

// refreshCatalog reads the tool list again and pushes the result, success or
// stale. The read itself is readCatalog; the push happens outside its lock.
func (s *runtimeSession) refreshCatalog(ctx context.Context) error {
	err := s.readCatalog(ctx)
	s.moved.note("tool_catalog_refreshed")
	return err
}

// refreshPrompts and refreshResources read the lists again (readPrompts,
// readResources) and push the result outside the offers lock.
func (s *runtimeSession) refreshPrompts(ctx context.Context) error {
	err := s.readPrompts(ctx)
	s.moved.note("prompt_list_refreshed")
	return err
}

func (s *runtimeSession) refreshResources(ctx context.Context) error {
	err := s.readResources(ctx)
	s.moved.note("resource_list_refreshed")
	return err
}
