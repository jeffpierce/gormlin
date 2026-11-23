package main

// announceShutdown tells the single-instance listener whether this host has
// decided to quit. While true, a second launch's forward is answered with the
// typed shutting_down reply (and not delivered) so that launch waits for the
// profile to be released instead of being told "ok" for work nobody will do.
// A declined quit (the page's Stay) turns it back off.
func (w *windowStartup) announceShutdown(on bool) {
	w.d.instance.SetShuttingDown(on)
}
