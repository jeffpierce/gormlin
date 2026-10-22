package appserver

// ProcessIdentity identifies the exact native process returned by the launcher.
// CreationToken is decimal FILETIME on Windows or start-time microseconds on Darwin.
type ProcessIdentity struct {
	PID           int
	CreationToken string
}

// PID identifies the attached process. Zero means no process is attached.
func (c *Conn) PID() int {
	return c.ProcessIdentity().PID
}

// ProcessIdentity returns the exact process identity captured at launch.
func (c *Conn) ProcessIdentity() ProcessIdentity {
	if c == nil {
		return ProcessIdentity{}
	}
	if c.processTree != nil {
		return c.processTree.identity()
	}
	if c.cmd == nil || c.cmd.Process == nil {
		return ProcessIdentity{}
	}
	return ProcessIdentity{PID: c.cmd.Process.Pid}
}
