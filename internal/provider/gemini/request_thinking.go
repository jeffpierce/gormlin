package gemini

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// thinkingControl is the one definition of how a Gemini thinking model takes
// effort. Discovery advertises it as the model's effort levels; the request
// builder encodes the selected level from it. Google's models list reports
// only "thinking": true, so the accepted values come from the model family,
// checked against the live API on 2026-10-21 (generateContent probes):
//
//   - every Gemini 3+ chat model accepted thinkingLevel LOW, MEDIUM and HIGH;
//   - MINIMAL was accepted by gemini-3-flash-preview, 3.5/3.6-flash, every
//     flash-lite, and robotics-er, and refused by 3.7/3.8-flash, 3.1-pro,
//     gemini-4-argon and the -latest aliases;
//   - gemma-4 accepted only MINIMAL and HIGH;
//   - Gemini 2.x chat models take a token thinkingBudget instead of a level.
//   - Gemini image models use their verified level set below; unverified
//     image families offer dynamic only, which sends no level or budget.
//
// "dynamic" is each thinking model's advertised default and means Gormlin
// sends no level, so Google's own per-model default applies. It is only the
// fallback: seam.ResolveConcreteEffort prefers a chat override, then the
// agent/Admin effort whenever the model offers that level. On a default
// install (Admin effort "medium") Gemini 3+ chat models therefore get
// thinkingLevel MEDIUM and 2.x chat models a thinkingBudget of 8192
// (2.5-flash-lite, which does not think by default, thinks); image models use
// only the levels listed below and otherwise fall back to dynamic. Gemma-4 has
// no "medium" and falls back to dynamic. Changing shared resolution is a
// change to the shared seam, not to this table.
type thinkingControl struct {
	kind    string // "level", "budget", or "summaries" (thoughts only, no effort control)
	levels  []string
	budgets map[string]int
}

const dynamicEffort = "dynamic"

var geminiVersion = regexp.MustCompile(`^gemini-(\d+)(?:\.(\d+))?-(.+)$`)

func thinkingControlFor(model string) thinkingControl {
	id := strings.TrimPrefix(strings.ToLower(model), "models/")
	full := []string{"minimal", "low", "medium", "high", dynamicEffort}
	standard := []string{"low", "medium", "high", dynamicEffort}
	if strings.HasPrefix(id, "gemma-") {
		return thinkingControl{kind: "level", levels: []string{"minimal", "high", dynamicEffort}}
	}
	if !strings.HasPrefix(id, "gemini-") {
		return thinkingControl{kind: "summaries"}
	}
	major, minor, variant := 0, 0, ""
	if m := geminiVersion.FindStringSubmatch(id); m != nil {
		major, _ = strconv.Atoi(m[1])
		minor, _ = strconv.Atoi(m[2])
		variant = m[3]
	}
	switch {
	case strings.Contains(variant, "-image"):
		if major == 3 && minor == 1 && strings.HasPrefix(variant, "flash-image") {
			// Google rejected MEDIUM live (400 INVALID_ARGUMENT, 2026-10-22).
			// Vercel documents only minimal/high for GA and preview:
			// https://vercel.com/ai-gateway/models/gemini-3.1-flash-image
			// https://vercel.com/ai-gateway/models/gemini-3.1-flash-image-preview
			return thinkingControl{kind: "level", levels: []string{"minimal", "high", dynamicEffort}}
		}
		// Other image families have no verified thinking levels here, so dynamic
		// prevents sending either an unsupported level or a 2.x thinking budget.
		return thinkingControl{kind: "level", levels: []string{dynamicEffort}}
	case major == 2 && strings.HasPrefix(variant, "pro"):
		return thinkingControl{kind: "budget", levels: []string{"low", "medium", "high", dynamicEffort},
			budgets: map[string]int{"low": 2048, "medium": 8192, "high": 32768}}
	case major == 2:
		return thinkingControl{kind: "budget", levels: []string{"none", "low", "medium", "high", dynamicEffort},
			budgets: map[string]int{"none": 0, "low": 1024, "medium": 8192, "high": 24576}}
	case strings.Contains(id, "flash-lite"), strings.Contains(id, "robotics-er"):
		return thinkingControl{kind: "level", levels: full}
	case major == 3 && minor <= 6 && strings.HasPrefix(variant, "flash"):
		return thinkingControl{kind: "level", levels: full}
	}
	return thinkingControl{kind: "level", levels: standard}
}

// effortCapability is what discovery publishes for a model whose listing says
// "thinking": true. A summaries-only model reports effort unsupported: it
// still streams thought summaries, but no effort setting is sent.
func (c thinkingControl) effortCapability() *seam.ModelEffortCapability {
	if c.kind == "summaries" {
		unsupported := false
		return &seam.ModelEffortCapability{Supported: &unsupported}
	}
	supported := true
	levels := make(map[string]seam.ModelCapabilitySupport, len(c.levels))
	for _, level := range c.levels {
		levels[level] = seam.ModelCapabilitySupport{Supported: &supported}
	}
	return &seam.ModelEffortCapability{Supported: &supported, Levels: levels, Default: dynamicEffort}
}

type wireThinkingConfig struct {
	IncludeThoughts bool   `json:"includeThoughts,omitempty"`
	ThinkingBudget  *int   `json:"thinkingBudget,omitempty"`
	ThinkingLevel   string `json:"thinkingLevel,omitempty"`
}

// thinkingPlan records what was decided for the "gemini request dispatch" line.
type thinkingPlan struct {
	observed bool
	control  string
	effort   string
	level    string
	budget   *int
	thoughts bool
	decision string
	reason   string
}

// thinkingConfig sends a thinking control only to a model whose observed
// listing says it thinks (discovery recorded an effort capability), and always
// asks for thought summaries there. An effort outside the model's levels is
// refused by name: capture only offers advertised levels, so a mismatch means
// the inventory changed after the message was accepted.
func thinkingConfig(req seam.DispatchRequest, model string) (*wireThinkingConfig, thinkingPlan, error) {
	plan := thinkingPlan{effort: req.ReasoningEffort}
	if req.Purpose != "context_compaction" &&
		(req.RouteModel == nil || req.RouteModel.Capabilities == nil || req.RouteModel.Capabilities.Effort == nil) {
		return nil, plan, nil
	}
	plan.observed = req.RouteModel != nil && req.RouteModel.Capabilities != nil && req.RouteModel.Capabilities.Effort != nil
	control := thinkingControlFor(model)
	plan.control = control.kind
	config := &wireThinkingConfig{IncludeThoughts: true}
	plan.thoughts = true
	if req.Purpose == "context_compaction" && control.kind == "summaries" {
		// The model always thinks and exposes no bound. Refusing would make
		// compaction fail for certain; proceeding lets the larger summary
		// reserve and the one capped-output retry try, and a still-truncated
		// summary fails by name in the message authority. Never refuse first.
		plan.decision, plan.reason = "thinking_not_boundable_proceeding", "context_summary_thinking_control_unavailable"
		return config, plan, nil
	}
	effort := req.ReasoningEffort
	if req.Purpose == "context_compaction" {
		// The summary is a bounded extraction pass; use the cheapest advertised
		// thinking level rather than inheriting the user's agent effort.
		previous := effort
		candidates := []string{"none", "minimal", "low"}
		for _, candidate := range candidates {
			for _, level := range control.levels {
				if candidate == level {
					effort = candidate
					break
				}
			}
			if effort == candidate {
				break
			}
		}
		plan.effort = effort
		plan.decision = "lowest_supported_thinking_setting"
		plan.reason = "context_summary"
		if req.ContextSummaryRetry {
			plan.reason = "context_summary_retry"
			if effort != "none" {
				plan.reason = "context_summary_retry_off_unsupported_lowest_valid_effort_used"
			}
		}
		if previous != effort && effort == "" {
			plan.reason = "no_thinking_effort_control_supported"
		}
	}
	if effort == dynamicEffort {
		plan.decision, plan.reason = "omit_thinking_level", "dynamic_effort_uses_model_default"
		return config, plan, nil
	}
	if effort == "" || effort == seam.ProviderDefaultEffort || control.kind == "summaries" {
		return config, plan, nil
	}
	known := false
	for _, level := range control.levels {
		known = known || level == effort
	}
	if !known {
		return nil, plan, refuseDetail("invalid_request_setting", "effort "+strconv.Quote(effort)+" is not one of this model's thinking levels "+strings.Join(control.levels, ","))
	}
	if control.kind == "level" {
		config.ThinkingLevel = strings.ToUpper(effort)
		plan.level = config.ThinkingLevel
		return config, plan, nil
	}
	budget := control.budgets[effort]
	config.ThinkingBudget, plan.budget = &budget, &budget
	config.IncludeThoughts = budget != 0
	plan.thoughts = config.IncludeThoughts
	return config, plan, nil
}
