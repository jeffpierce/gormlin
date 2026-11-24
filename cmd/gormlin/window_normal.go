package main

import "context"

// The same graph survives every failed stage. The lifetime coordinator reads
// w.normal under finalizeMu; it never has to recover an owner from an error bag.
func (w *windowStartup) composeNormal(ctx context.Context, d windowDeps) (*windowNormal, error) {
	if w.composition == nil {
		normal := &windowNormal{}
		c := &normalComposition{w: w, d: d, normal: normal}
		c.steps = []normalCompositionStep{
			{"metadata", c.metadata},
			{"foundation", c.foundation},
			{"palace", c.palace},
			{"goals", c.goals},
			{"routes", c.routes},
			{"runtime", c.runtime},
			{"dag_store", c.dagStoreStage},
			{"dag_registration", c.dagRegistration},
			{"dag_bindings", c.dagBindings},
			{"dag_runtime", c.dagRuntime},
			{"browser", c.browser},
			{"conversation_tools", c.conversationTools},
			{"review", c.reviewStage},
			{"review_producers", c.reviewProducers},
			{"heartbeats", c.heartbeats},
			{"heartbeat_tools", c.heartbeatTools},
			{"job_tools", c.jobTools},
			{"job_results", c.jobResultsStage},
			{"work_runtime", c.workRuntime},
			{"bridge_dependencies", c.bridgeDeps},
			{"discord", c.discordStage},
			{"state_sources", c.stateSources},
			{"permissions", c.permissions},
			{"provider_admin", c.providerAdmin},
			{"ready", c.ready},
			{"policy_parks", c.policyParks},
			{"receipt", c.receipt},
		}
		w.mu.Lock()
		w.normal, w.composition = normal, c
		w.mu.Unlock()
	}
	c := w.composition
	// Before the first successful metadata capture there are no composed owners.
	if c.next == 0 {
		c.d = d
	}
	return c.normal, c.resume(ctx)
}
