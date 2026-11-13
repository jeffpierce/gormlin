//go:build windows

package cef

import "time"

// logSlow reports a native call that left CEF unserviced past
// nativeSlowThreshold. The first boot repeats known startup work (CEF
// initialization, first browser creation), so inside starvationStartupGrace it
// is an INFO receipt; later it is a WARN, once per operation (the caller's
// warned flag), with the recovery logged as an INFO receipt.
func (p *nativePump) logSlow(msg string, op *nativeOperation, gap time.Duration) {
	fields := p.stallFields(op, gap)
	if sinceBoot := time.Since(starvationBoot); sinceBoot < starvationStartupGrace {
		p.log.Info(msg, append(fields, "receipt", true, "phase", "startup",
			"startup_grace_ms", starvationStartupGrace.Milliseconds())...)
		return
	}
	p.log.Warn(msg, append(fields, "cause", op.stallCause(),
		"effect", "cef_work_delayed_until_serviced_again")...)
}

// logRecovered closes a warned stall: CEF was serviced again, either by a
// nested modal loop or because the call returned.
func (p *nativePump) logRecovered(op *nativeOperation, gap time.Duration, by string) {
	p.log.Info("cef.native.recovered", append(p.stallFields(op, gap),
		"receipt", true, "recovered_by", by)...)
}

// logServicedReturn is the debug record of a long call whose nested modal
// loop kept CEF serviced, such as a window drag.
func (p *nativePump) logServicedReturn(op *nativeOperation, gap time.Duration) {
	if modalDebugEnabled(p.log) {
		p.log.Debug("cef.native.serviced_return", p.stallFields(op, gap)...)
	}
}

func (p *nativePump) stallFields(op *nativeOperation, gap time.Duration) []any {
	return append(p.operationFields(op), "unserviced_ms", gap.Milliseconds(),
		"threshold_ms", nativeSlowThreshold.Milliseconds(),
		"nested_loop", nestedLoopName(op.nested.loop.Load()),
		"nested_loop_open", op.nested.open.Load(),
		"nested_services", op.nested.services.Load())
}
