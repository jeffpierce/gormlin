package providerhost

import "github.com/jeffpierce/gormlin/internal/seam"

func probeOutcomeActive(state string) bool {
	return state == "queued" || state == "running" || state == "pending"
}

// Claim after validation/preparation, before the account gate. A replay is a
// read of the same request, never another paid probe. Conflicting identity fails.
func (a *AccountAdmin) claimProbeCommand(request seam.ProviderAccountUpdate, observation *accountProbeObservation) (*seam.CompatProbeReport, error) {
	a.probeMu.Lock()
	defer a.probeMu.Unlock()
	if existing, ok := a.probeReports[request.CommandID]; ok {
		if request.Action != seam.ProviderAccountProbe || existing.AccountID != request.AccountID || existing.Model != request.Model {
			return nil, accountError(seam.CodeConfigConflict, "account_probe_command_conflict")
		}
		copy := cloneProbeReport(existing)
		return &copy, nil
	}
	if request.Action != seam.ProviderAccountProbe {
		return nil, nil
	}
	report := &seam.CompatProbeReport{CommandID: request.CommandID, AccountID: request.AccountID,
		Model: request.Model, SaveState: "queued", Steps: []seam.CompatProbeStep{},
		Attempts: []seam.CompatProbeAttempt{}, Dialect: []seam.CompatDialectView{}}
	observation.report = report
	if a.probeReports == nil {
		a.probeReports = make(map[seam.OpaqueID]seam.CompatProbeReport)
	}
	a.probeReports[request.CommandID] = cloneProbeReport(*report)
	return nil, nil
}

// Called only by the synchronous command owner. Readers receive detached values
// under probeMu and do not need the account gate or shared usage writer's mutex.
func (a *AccountAdmin) probeAttemptProgress(report *seam.CompatProbeReport, attempt seam.CompatProbeAttempt) {
	copy := cloneProbeAttempts([]seam.CompatProbeAttempt{attempt})[0]
	for i := range report.Attempts {
		if report.Attempts[i].AttemptID == attempt.AttemptID {
			report.Attempts[i] = copy
			a.retainProbeOutcome(report)
			return
		}
	}
	report.Attempts = append(report.Attempts, copy)
	a.retainProbeOutcome(report)
}
