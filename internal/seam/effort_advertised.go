package seam

import (
	"sort"
	"strings"
)

// AdvertisedEffort is the concrete effort menu a model offers: every level the
// route did not mark unsupported, plus the model's own default when it names
// one. It is the only input the "what effort is sent" rule needs.
type AdvertisedEffort struct {
	Levels  []string
	Default string
}

var knownEffortOrder = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}

func effortRank(level string) int {
	for i, known := range knownEffortOrder {
		if strings.EqualFold(known, level) {
			return i
		}
	}
	return len(knownEffortOrder)
}

// AdvertisedEffortLevels lists the selectable levels. Unknown support counts as
// offered (the provider named the level); explicit false and a false
// route-level flag remove it. ProviderDefaultEffort is never a level.
func AdvertisedEffortLevels(c *ModelEffortCapability) AdvertisedEffort {
	if c == nil || (c.Supported != nil && !*c.Supported) {
		return AdvertisedEffort{}
	}
	out := AdvertisedEffort{}
	for level, support := range c.Levels {
		if level == ProviderDefaultEffort || !ValidReasoningEffort(level) || (support.Supported != nil && !*support.Supported) {
			continue
		}
		out.Levels = append(out.Levels, level)
	}
	sort.Slice(out.Levels, func(i, j int) bool {
		a, b := effortRank(out.Levels[i]), effortRank(out.Levels[j])
		if a != b {
			return a < b
		}
		return out.Levels[i] < out.Levels[j]
	})
	if out.Has(c.Default) {
		out.Default = c.Default
	}
	return out
}

func (a AdvertisedEffort) Has(level string) bool {
	for _, item := range a.Levels {
		if item == level {
			return true
		}
	}
	return false
}

// ResolveConcreteEffort is the decision of which effort token a request
// carries. Source is one of chat, agent, admin, model (the advertised default),
// fallback (medium, else the first level) or none (the model advertises no
// effort control, so nothing is sent).
//
// The composer displays the same rule from frontend/src/bridge/modelCapabilities.ts
// resolveConcreteEffort; keep the two in step. Order: a valid chat override;
// the agent/Admin default if it is a level; the advertised default; "medium";
// the first level.
func ResolveConcreteEffort(adv AdvertisedEffort, chatOverride string, inherited ResolvedEffort) ResolvedEffort {
	if len(adv.Levels) == 0 {
		return ResolvedEffort{Source: "none"}
	}
	if adv.Has(chatOverride) {
		return ResolvedEffort{Value: chatOverride, Source: "chat"}
	}
	if adv.Has(inherited.Value) {
		return inherited
	}
	if adv.Default != "" {
		return ResolvedEffort{Value: adv.Default, Source: "model"}
	}
	if adv.Has("medium") {
		return ResolvedEffort{Value: "medium", Source: "fallback"}
	}
	return ResolvedEffort{Value: adv.Levels[0], Source: "fallback"}
}
