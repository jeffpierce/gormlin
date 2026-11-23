package ms365mcp

import "github.com/jeffpierce/gormlin/internal/seam"

type sinkBox struct{ sink seam.StateChangeSink }

// SetStateChangeSink gives the manager the sink its state changes are pushed
// through.
func (m *Manager) SetStateChangeSink(sink seam.StateChangeSink) {
	m.sink.Store(&sinkBox{sink: sink})
}

// signInSettled tells the page that the browser sign-in ended (signed in,
// failed or cancelled), so the Microsoft 365 panel reads the status once. It is
// called after the manager's lock is released.
func (m *Manager) signInSettled() {
	m.push("sign_in_settled")
}

// viewKey is what the Microsoft 365 panel shows that a person or the server can
// change: the settled state, account, cause, scope list and saved ids, and
// whether the server is installed.
type viewKey struct {
	installed bool
	settings  Settings
	state     string
	account   string
	cause     string
	scopes    string
}

// viewLocked reads the key under m.mu. It does not run a process.
func (m *Manager) viewLocked() viewKey {
	_, installed := m.layout.installedVersion()
	var scopes string
	for _, scope := range m.scopes {
		scopes += scope + "\n"
	}
	return viewKey{installed: installed, settings: m.settings, state: m.state, account: m.account, cause: m.cause, scopes: scopes}
}

// push tells every window the Microsoft 365 panel moved. The caller has already
// released m.mu. A push carries no data: the page reads the status once.
func (m *Manager) push(reason string) {
	m.log.Info("ms365 state pushed", "module", "mcp.ms365", "reason", reason)
	if box := m.sink.Load(); box != nil && box.sink != nil {
		box.sink.Changed(seam.StateTopicMS365, seam.StateScopeGlobal, 0)
	}
}

