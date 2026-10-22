package catalog

import (
	"regexp"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// OpenAIEffortMatch is the reasoning-effort decision for one model ID that
// OpenAI's /v1/models listed.
type OpenAIEffortMatch struct {
	// Capability always carries a Basis; it has levels only when Gormlin
	// offers (and sends) an effort for this model.
	Capability *seam.ModelEffortCapability
	Kind       string
	// Entry is the catalog entry used; empty for a name-pattern or
	// unrecognized ID.
	Entry string
	// Rule is how the ID reached Entry: exact, listed_id (a snapshot or
	// alias the page lists), dated_snapshot, fine_tune, name_pattern or none.
	Rule    string
	Levels  []string
	Default string
	Fetched string
}

var openAIDatedSnapshot = regexp.MustCompile(`^(.+)-[0-9]{4}-[0-9]{2}-[0-9]{2}$`)

// OpenAIEffortFor resolves a listed OpenAI model ID against the embedded
// catalog. It fails only when the embedded catalog itself is invalid.
func OpenAIEffortFor(modelID string) (OpenAIEffortMatch, error) {
	c, err := loadOpenAIEffort()
	if err != nil {
		return OpenAIEffortMatch{}, err
	}
	return c.match(modelID), nil
}

type openAIEffortCandidate struct{ id, rule string }

// derivedOpenAIIDs lists the ID, then the base of an "ft:<base>:..." fine-tune,
// then that ID without a -YYYY-MM-DD snapshot date.
func derivedOpenAIIDs(id string) []openAIEffortCandidate {
	out := []openAIEffortCandidate{{id: id, rule: "exact"}}
	current, rule := id, "dated_snapshot"
	if rest, ok := strings.CutPrefix(id, "ft:"); ok {
		if base, _, found := strings.Cut(rest, ":"); found && base != "" {
			current, rule = base, "fine_tune"
			out = append(out, openAIEffortCandidate{id: base, rule: rule})
		}
	}
	if parts := openAIDatedSnapshot.FindStringSubmatch(current); parts != nil {
		out = append(out, openAIEffortCandidate{id: parts[1], rule: rule})
	}
	return out
}

func (c *openAIEffortCatalog) match(id string) OpenAIEffortMatch {
	candidates := derivedOpenAIIDs(id)
	for _, candidate := range candidates {
		entry, ok := c.byID[candidate.id]
		if !ok {
			continue
		}
		rule := candidate.rule
		if rule == "exact" && entry.model != id {
			rule = "listed_id"
		}
		return c.resolved(entry.kind, entry.model, rule, hasSegment(entry.model, "pro"))
	}
	name := candidates[len(candidates)-1].id
	if c.reasoningName(name) {
		return c.resolved(seam.EffortBasisFamily, "", "name_pattern", hasSegment(name, "pro"))
	}
	return c.resolved(seam.EffortBasisUnrecognized, "", "none", false)
}

func (c *openAIEffortCatalog) reasoningName(id string) bool {
	for _, part := range strings.Split(id, "-") {
		if c.excluded[part] {
			return false
		}
	}
	for _, pattern := range c.patterns {
		if pattern.MatchString(id) {
			return true
		}
	}
	return false
}

func (c *openAIEffortCatalog) resolved(kind, model, rule string, pro bool) OpenAIEffortMatch {
	basis := &seam.ModelEffortBasis{Kind: kind, Model: model}
	if model != "" && kind != seam.EffortBasisUnrecognized && kind != seam.EffortBasisFamily {
		basis.SourceURL = c.pagePrefix + model
	}
	capability := &seam.ModelEffortCapability{Basis: basis}
	yes, no := true, false
	// Support flags state only what a page says: a published level is
	// supported; an inferred level, and a name-matched model, stay unknown.
	var levels []string
	var levelSupport *bool
	switch kind {
	case seam.EffortBasisPublished:
		levels, capability.Default = c.published[model].Levels, c.published[model].Default
		capability.Supported, levelSupport = &yes, &yes
	case seam.EffortBasisUnpublished:
		levels, capability.Supported, basis.Pro = c.accepted[pro], &yes, pro
	case seam.EffortBasisFamily:
		levels, basis.Pro = c.accepted[pro], pro
	case seam.EffortBasisNotReasoning, seam.EffortBasisNotAccepted:
		capability.Supported = &no
	}
	if len(levels) > 0 {
		capability.Levels = make(map[string]seam.ModelCapabilitySupport, len(levels))
		for _, level := range levels {
			support := seam.ModelCapabilitySupport{}
			if levelSupport != nil {
				value := *levelSupport
				support.Supported = &value
			}
			capability.Levels[level] = support
		}
	}
	advertised := seam.AdvertisedEffortLevels(capability)
	return OpenAIEffortMatch{Capability: capability, Kind: kind, Entry: model, Rule: rule,
		Levels: advertised.Levels, Default: advertised.Default, Fetched: c.fetched}
}
