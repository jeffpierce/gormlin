package main

import (
	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (w *windowStartup) watchShellChannelRetirement(host *cef.Host) {
	select {
	case <-host.WindowClosing():
		w.retireShellChannel("window_closing")
	case <-host.WindowClosed():
		w.retireShellChannel("window_closed")
	}
}

func (w *windowStartup) retireShellChannel(cause string) {
	w.retireOnce.Do(func() {
		jobsCancelled := w.lanes.Retire()
		w.cancel()
		w.sh.RetireCEFPageChannel()
		w.log.Info("shell.cef.channel.retired",
			"module", string(seam.ModuleShell), "receipt", true,
			seam.LogKeyOperationID, string(seam.NewOpaqueID()),
			"decision", "retired", "cause", cause, "jobs_cancelled", jobsCancelled)
	})
}
