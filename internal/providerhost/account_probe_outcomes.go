package providerhost

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const retainedProbeOutcomes = 256

func cloneProbeReport(report seam.CompatProbeReport) seam.CompatProbeReport {
	report.Steps = append([]seam.CompatProbeStep{}, report.Steps...)
	report.Dialect = append([]seam.CompatDialectView{}, report.Dialect...)
	report.Attempts = cloneProbeAttempts(report.Attempts)
	report.Account = cloneProbeAccount(report.Account)
	return report
}

func (a *AccountAdmin) SetStateChangeSink(sink seam.StateChangeSink) {
	a.probeMu.Lock()
	a.probeSink = sink
	ids := make([]seam.OpaqueID, 0, len(a.probeReports))
	for id := range a.probeReports {
		ids = append(ids, id)
	}
	a.probeMu.Unlock()
	if sink != nil {
		for _, id := range ids {
			sink.Changed(seam.StateTopicProviderProbe, string(id), 0)
		}
	}
}

func (a *AccountAdmin) retainProbeOutcome(report *seam.CompatProbeReport) {
	if report == nil {
		return
	}
	a.probeMu.Lock()
	if a.probeReports == nil {
		a.probeReports = make(map[seam.OpaqueID]seam.CompatProbeReport)
	}
	previous, exists := a.probeReports[report.CommandID]
	a.probeReports[report.CommandID] = cloneProbeReport(*report)
	if !probeOutcomeActive(report.SaveState) && (!exists || probeOutcomeActive(previous.SaveState)) {
		a.probeTerminal = append(a.probeTerminal, report.CommandID)
	}
	for len(a.probeTerminal) > retainedProbeOutcomes {
		id := a.probeTerminal[0]
		a.probeTerminal = a.probeTerminal[1:]
		if retained := a.probeReports[id]; !probeOutcomeActive(retained.SaveState) {
			delete(a.probeReports, id)
		}
	}
	sink := a.probeSink
	a.probeMu.Unlock()
	if sink != nil {
		sink.Changed(seam.StateTopicProviderProbe, string(report.CommandID), int64(report.SavedRevision))
	}
}

// Reads do not reconcile, probe or publish configuration. The synchronous
// command (or settings recovery owner) progresses; readers need neither gate.
func (a *AccountAdmin) ReadProviderProbeOutcome(ctx context.Context, request seam.ProviderProbeOutcomeRequest) (seam.ProviderProbeOutcomeReply, error) {
	out := seam.ProviderProbeOutcomeReply{SchemaVersion: seam.ProviderProbeOutcomeSchema, CommandID: request.CommandID, AccountID: request.AccountID}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	a.probeMu.Lock()
	defer a.probeMu.Unlock()
	if report, exists := a.probeReports[request.CommandID]; exists && report.AccountID == request.AccountID {
		copy := cloneProbeReport(report)
		out.Available, out.Report = true, &copy
	}
	return out, nil
}
