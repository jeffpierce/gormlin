package seam

// ModelEffortBasis says where effort facts came from when the provider's own
// model listing did not report them (OpenAI's /v1/models reports none). It is
// absent when the provider route reported the facts itself. The composer turns
// it into the Effort chip's tooltip; the acceptance receipt logs it.
type ModelEffortBasis struct {
	// Kind is one of the EffortBasis* values.
	Kind string `json:"kind"`
	// Model is the catalog entry the facts come from. It differs from the
	// listed model ID for a snapshot, alias or fine-tune of that entry.
	Model string `json:"model,omitempty"`
	// SourceURL is the provider page the entry was read from, when there is one.
	SourceURL string `json:"source_url,omitempty"`
	// Pro marks an unpublished or family basis whose levels are the ones every
	// published pro model accepts. The host decides it from the catalog entry,
	// or for a family match from the base name with any ft:/snapshot parts
	// removed, so the composer never re-derives it from the listed ID.
	Pro bool `json:"pro,omitempty"`
}

const (
	// EffortBasisPublished: the levels are the ones the provider publishes on
	// Model's page.
	EffortBasisPublished = "published"
	// EffortBasisUnpublished: Model's page marks a reasoning model but
	// publishes no levels, so the levels are the ones every model with
	// published levels accepts.
	EffortBasisUnpublished = "unpublished"
	// EffortBasisFamily: the model is not in the catalog, but its name marks
	// a reasoning model, so it gets the same accepted-everywhere levels.
	EffortBasisFamily = "family"
	// EffortBasisNotReasoning: Model's page lists no reasoning support.
	EffortBasisNotReasoning = "not_reasoning"
	// EffortBasisNotAccepted: a reasoning model that takes no effort setting.
	EffortBasisNotAccepted = "effort_not_accepted"
	// EffortBasisUnrecognized: not in the catalog and not named like a
	// reasoning model, so no effort is offered or sent.
	EffortBasisUnrecognized = "unrecognized"
)

func cloneEffortBasis(src *ModelEffortBasis) *ModelEffortBasis {
	if src == nil {
		return nil
	}
	out := *src
	return &out
}
