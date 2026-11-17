package message

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// resolveNativeBudget derives the native dispatch's usable budget and its
// compaction threshold. The window is the measured one when the conversation
// has a reading for this model (the provider-reported window on a native
// route), else the shared resolution order non-native preparation uses, so a
// fresh thread is budgeted before its first usage report. The same budget
// decides the host's pre-turn compaction and is the threshold the native
// agent is configured to compact at between its own requests.
func (a *Authority) resolveNativeBudget(ctx context.Context, req seam.DispatchRequest, out *nativeContextPressure) {
	m := out.measurement
	var window int64
	if m.WindowTokens != nil && *m.WindowTokens > 0 {
		window = contextbudget.LimitWindow(*m.WindowTokens, m.ConfiguredWindowTokens)
		out.windowSource, out.windowReason = m.WindowSource, m.WindowSourceReason
		if out.windowSource == "" {
			out.windowSource = "measurement"
		}
	} else {
		var configured *int64
		full := false
		if req.RequestSettings != nil {
			configured, full = req.RequestSettings.ContextWindowTokens, req.RequestSettings.FullInputWindow
		}
		resolved, _ := a.preparationWindow(ctx, req, configured, full)
		window = contextbudget.LimitWindow(resolved.Tokens, configured)
		out.windowSource, out.windowReason = resolved.Source, resolved.Reason
	}
	out.budget = out.policy.ForWindow(window, req.MaxTokens)
	out.autoCompactTokens, _ = out.policy.AutoSummarizeFrom(out.budget)
}

// dispatchBudget is what the native adapter receives: the window, the usable
// budget and the threshold it configures the thread with.
func (p nativeContextPressure) dispatchBudget(hostToolTokens int64) *seam.DispatchContextBudget {
	if p.budget.InputWindowTokens <= 0 {
		return nil
	}
	out := &seam.DispatchContextBudget{WindowTokens: p.budget.InputWindowTokens, WindowSource: p.windowSource,
		HostToolTokens: hostToolTokens, AutoCompactTokens: p.autoCompactTokens}
	if p.budget.Viable {
		out.UsableTokens = p.budget.UsableTokens
	}
	return out
}
