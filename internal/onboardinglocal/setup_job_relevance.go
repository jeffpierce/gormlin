package onboardinglocal

// setupRecoveryRelevant is shared by admission and the operator projection.
// A local installer or unresolved local cleanup is machine-wide; other setup
// effects are scoped to their exact configured endpoint.
func setupRecoveryRelevant(current string, previous setupConsent, cleanup bool) bool {
	if current == previous.Endpoint {
		return true
	}
	_, currentScope, currentErr := setupEndpoint(current)
	_, previousScope, previousErr := setupEndpoint(previous.Endpoint)
	return currentErr == nil && previousErr == nil && currentScope == "local" && previousScope == "local" &&
		(previous.Action == "install" || cleanup)
}

// A completed phase is a saved observation, not proof that an interrupted
// multi-phase setup finished. Reviewing the latter does not settle cleanup.
func setupOutcomeNeedsReview(view SetupJobView) bool {
	return view.EffectState == "intent" || view.EffectState == "unconfirmed" ||
		(view.JobState == "interrupted" && view.EffectPhase != "")
}

func setupRecoveryPending(view SetupJobView, cleanup bool) bool {
	return cleanup || (!view.EffectAcknowledged && setupOutcomeNeedsReview(view))
}
