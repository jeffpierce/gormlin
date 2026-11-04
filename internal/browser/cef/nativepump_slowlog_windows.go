//go:build windows

package cef

import "time"

// logSlow reports a native call that ran past nativeSlowThreshold. The first
// boot repeats known startup work (CEF initialization, first browser creation),
// so inside starvationStartupGrace it is an INFO receipt; later it is a WARN,
// once per operation (the caller's warned flag), with recovery logged at INFO.
func (p *nativePump) logSlow(msg string, op *nativeOperation) {
	fields := p.operationFields(op)
	if sinceBoot := time.Since(starvationBoot); sinceBoot < starvationStartupGrace {
		p.log.Info(msg, append(fields, "receipt", true, "phase", "startup",
			"startup_grace_ms", starvationStartupGrace.Milliseconds())...)
		return
	}
	p.log.Warn(msg, append(fields, "cause", "native_call_over_threshold",
		"effect", "cef_work_delayed_until_the_call_returns")...)
}
