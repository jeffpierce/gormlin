package conversation

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PreparedAgentRecovery is process-local bounded evidence, not permission to
// retry or evidence that a child or worktree effect did not occur. An unknown
// failure must remain held until its original action can be reconciled.
type PreparedAgentRecovery struct {
	Failed         bool                                 `json:"failed"`
	Known          bool                                 `json:"known"`
	Disposition    string                               `json:"disposition,omitempty"`
	Kind           string                               `json:"kind,omitempty"`
	Code           seam.Code                            `json:"code,omitempty"`
	Phase          seam.Phase                           `json:"phase,omitempty"`
	Retry          seam.Retryability                    `json:"retryability,omitempty"`
	Fallback       seam.FallbackDisposition             `json:"fallback,omitempty"`
	Resume         seam.ResumptionDisposition           `json:"resumption,omitempty"`
	Present        seam.Presentation                    `json:"presentation,omitempty"`
	Source         string                               `json:"source,omitempty"`
	Cause          string                               `json:"cause,omitempty"`
	Duplicate      *seam.StandingAgentDuplicateEvidence `json:"duplicate,omitempty"`
	Truncated      bool                                 `json:"truncated,omitempty"`
	DetailsOmitted bool                                 `json:"details_omitted,omitempty"`
}

// AgentRecovery returns a detached summary, never the original error graph.
// The ordinary admission path continues to return that original error.
func (p PreparedChildAdmission) AgentRecovery() PreparedAgentRecovery {
	return clonePreparedAgentRecovery(p.inner.agentRecovery)
}

func summarizePreparedAgentFailure(err error) PreparedAgentRecovery {
	if err == nil {
		return PreparedAgentRecovery{}
	}
	unknown := PreparedAgentRecovery{Failed: true, Kind: "unclassified", Disposition: "hold"}
	if err == context.Canceled {
		return PreparedAgentRecovery{Failed: true, Known: true, Kind: "context_cancelled", Disposition: "hold"}
	}
	if err == context.DeadlineExceeded {
		return PreparedAgentRecovery{Failed: true, Known: true, Kind: "context_deadline", Disposition: "hold"}
	}
	// Do not walk arbitrary Unwrap or As implementations: a wrapper can hold
	// additional graph state that a bounded summary cannot faithfully retain.
	t, ok := err.(seam.TypedError)
	if !ok || t.Code != seam.CodeAgentUnavailable || t.Phase != seam.PhaseValidation ||
		t.Retryability != seam.RetryReconcileFirst || t.Fallback != seam.FallbackNever ||
		t.Resumption != seam.ResumptionNone || t.Presentation != seam.PresentationOperatorAttention ||
		t.CauseType != "" || t.UnderlyingCause.Reason != "" || t.UnderlyingCause.ProviderStatus != "" ||
		t.UnderlyingCause.ProviderRequestID != "" || t.UnderlyingCause.RetryAfterMS != nil ||
		len(t.UnderlyingCause.CauseChain) != 0 || t.UnderlyingCause.ContextOverflow != nil {
		return unknown
	}
	source, cause, known := preparedAgentCause(t.UnderlyingCause.Source, t.UnderlyingCause.Type)
	if !known {
		return unknown
	}
	r := PreparedAgentRecovery{Failed: true, Known: true, Kind: "standing_agent", Disposition: "hold", Code: seam.CodeAgentUnavailable,
		Phase: seam.PhaseValidation, Retry: seam.RetryReconcileFirst, Fallback: seam.FallbackNever,
		Resume: seam.ResumptionNone, Present: seam.PresentationOperatorAttention, Source: source, Cause: cause,
		DetailsOmitted: t.Message != "" || t.UnderlyingCause.Message != ""}
	if cause == "agent_def_duplicate" {
		d := t.StandingAgentDuplicate
		if d == nil || d.Total < 2 || d.Count < 0 || d.Count > len(d.EntryIDs) || d.Count > d.Total || d.Count != min(d.Total, len(d.EntryIDs)) {
			return unknown
		}
		for i := 0; i < d.Count; i++ {
			if d.EntryIDs[i] <= 0 {
				return unknown
			}
		}
		copy := *d
		r.Duplicate = &copy
		r.Truncated = copy.Total > copy.Count
	} else if t.StandingAgentDuplicate != nil {
		return unknown
	}
	// JSON is the transferable representation. Keep the aggregate budget,
	// including every field and identifier, below the approved 4 KiB ceiling.
	b, err := json.Marshal(r)
	if err != nil || len(b) > 4096 {
		return unknown
	}
	return r
}

// Copy recognized short causes rather than retaining producer-owned backing
// storage, which can be much larger than the visible substring.
func preparedAgentCause(source, cause string) (string, string, bool) {
	if source == "config" {
		switch cause {
		case "authority_unavailable", "identity_missing", "palace_agents_unavailable", "identity_unavailable":
			return "config", strings.Clone(cause), true
		}
	}
	if source == "palace.agents" {
		switch cause {
		case "palace_unavailable", "agent_id_invalid", "agent_def_unreadable", "agent_entry_missing", "agent_entry_archived", "role_tools_unreadable", "agent_def_duplicate":
			return "palace.agents", strings.Clone(cause), true
		}
	}
	return "", "", false
}
