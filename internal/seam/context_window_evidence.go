package seam

import "time"

type ContextWindowDecisionSource string
type ContextWindowObservationSource string
type ContextWindowEvidenceReason string

const (
	ContextWindowDecisionNone                   ContextWindowDecisionSource = ""
	ContextWindowDecisionOperatorConfigured     ContextWindowDecisionSource = "operator_configured"
	ContextWindowDecisionMemoryCapped           ContextWindowDecisionSource = "memory_capped_context"
	ContextWindowDecisionMemoryBelowMinimum     ContextWindowDecisionSource = "memory_cap_below_minimum"
	ContextWindowDecisionTrained                ContextWindowDecisionSource = "trained_context"
	ContextWindowDecisionTrainedCapUnreported   ContextWindowDecisionSource = "trained_context_cap_unreported"
	ContextWindowDecisionTrainedOperatorCeiling ContextWindowDecisionSource = "trained_context_operator_ceiling"
	ContextWindowDecisionOllamaDefault          ContextWindowDecisionSource = "ollama_default_window"
	ContextWindowDecisionTrainedUnavailable     ContextWindowDecisionSource = "trained_context_unavailable"
	ContextWindowDecisionRemote                 ContextWindowDecisionSource = "remote_route_not_observed"
	ContextWindowDecisionLegacyUnconfirmed      ContextWindowDecisionSource = "legacy_unconfirmed"
)

const (
	ContextWindowObservationNone         ContextWindowObservationSource = ""
	ContextWindowObservationOllamaRunner ContextWindowObservationSource = "ollama_loaded_runner"
	ContextWindowObservationCodexNative  ContextWindowObservationSource = "codex_native_usage"
)

const (
	ContextWindowEvidenceNone              ContextWindowEvidenceReason = ""
	ContextWindowEvidenceLoadFailed        ContextWindowEvidenceReason = "load_failed"
	ContextWindowEvidenceRunnerReadFailed  ContextWindowEvidenceReason = "runner_read_failed"
	ContextWindowEvidenceRunnerNotReported ContextWindowEvidenceReason = "runner_not_reported"
	ContextWindowEvidenceRemote            ContextWindowEvidenceReason = "remote_route_not_observed"
	ContextWindowEvidenceLegacyUnconfirmed ContextWindowEvidenceReason = "legacy_unconfirmed"
)

// ContextWindowEvidence separates the request's planning bound from an exact
// provider observation. A positive plan is never proof of the window that ran.
// ObservedTokens requires a recognized ObservationSource and ObservedAt. Counts
// are nil when absent, never a fabricated observed zero. This evidence says
// nothing about whether the separate input-token numerator was measured.
type ContextWindowEvidence struct {
	PlannedTokens     *int64                         `json:"planned_tokens"`
	ObservedTokens    *int64                         `json:"observed_tokens"`
	DecisionSource    ContextWindowDecisionSource    `json:"decision_source"`
	ObservationSource ContextWindowObservationSource `json:"observation_source"`
	ObservationReason ContextWindowEvidenceReason    `json:"observation_reason"`
	ObservedAt        *time.Time                     `json:"observed_at"`
}
