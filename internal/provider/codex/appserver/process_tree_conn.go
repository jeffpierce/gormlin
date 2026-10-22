package appserver

// Close invalidates auth and releases either the managed tree or legacy child.
func (c *Conn) Close() error {
	if gate := c.authGate.Load(); gate != nil {
		gate.fail("process_closed")
	}
	c.processOnce.Do(func() {
		if c.processTree != nil {
			c.finish()
			c.closeErr = c.processTree.close(c.cmd)
			if c.procCancel != nil {
				c.procCancel()
			}
			c.wmu.Lock()
			if c.w != nil {
				_ = c.w.Close()
				c.w = nil
			}
			c.wmu.Unlock()
			return
		}
		c.finish()
		if c.procCancel != nil {
			c.procCancel()
		} else if c.cmd != nil && c.cmd.Process != nil {
			_ = killProcessTree(c.cmd)
		}
		if c.cmd != nil && c.cmd.Process != nil {
			_ = c.cmd.Wait()
		}
		c.wmu.Lock()
		if c.w != nil {
			_ = c.w.Close()
			c.w = nil
		}
		c.wmu.Unlock()
	})
	return c.closeErr
}
