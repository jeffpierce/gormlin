package main

import (
	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// shellRetired is the run-context cancel cause when the shell channel retires, so the
// run receipt names the window event (window_closing, window_closed) instead of "interrupt".
type shellRetired string

func (c shellRetired) Error() string { return "shell channel retired: " + string(c) }

func (w *windowStartup) watchShellChannelRetirement(host *cef.Host) {
	<-host.Retired()
	// Native retirement ends the page transport, not retained application
	// observers. The coordinator joins final callbacks before cancelling w.ctx.
	w.sh.RetireCEFPageChannel()
}

func (w *windowStartup) retireShellChannel(cause string) {
	w.retireOnce.Do(func() {
		jobsCancelled := w.lanes.Retire()
		w.cancel(shellRetired(cause))
		w.sh.RetireCEFPageChannel()
		w.log.Info("shell.cef.channel.retired",
			"module", string(seam.ModuleShell), "receipt", true,
			seam.LogKeyOperationID, string(seam.NewOpaqueID()),
			"decision", "retired", "cause", cause, "jobs_cancelled", jobsCancelled)
	})
}
