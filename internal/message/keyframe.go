package message

import (
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/assets"
	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// formatHarnessKeyframe renders a compact status stamp for this accepted turn.
// Historical sent stamps remain immutable and are projected from their saved
// bytes; this formatter is only for a newly accepted turn. tier is the turn's
// resolved permission tier, the value the tool gate enforces
// (tools.ExecutionContext.PermissionTier, set from opState.permissionTier).
func formatHarnessKeyframe(now time.Time, history seam.Transcript, binding seam.BindingCoordinate, tier seam.PermissionTier, effort string,
	measurement seam.ContextWindowMeasurement, replyMaxTokens ...int64) string {
	return formatHarnessKeyframeWithPolicy(now, history, binding, tier, effort, measurement, contextbudget.DefaultPolicy, replyMaxTokens...)
}

func formatHarnessKeyframeWithPolicy(now time.Time, history seam.Transcript, binding seam.BindingCoordinate, tier seam.PermissionTier, effort string,
	measurement seam.ContextWindowMeasurement, policy contextbudget.Policy, replyMaxTokens ...int64) string {
	model := binding.VendorModelID
	if model == "" {
		model = "-"
	}
	if effort == "" {
		effort = "-"
	}
	fields := []string{fmt.Sprintf("%s %s", now.Format("Mon"), now.Format("2006-01-02T15:04MST"))}
	if previous := previousKeyframeAt(history); !previous.IsZero() {
		fields[0] += " " + keyframeDelta(now.Sub(previous))
	}
	fresh := len(history.Entries) == 0 && (history.Recovery == nil || history.Recovery.Previous == nil)
	fields = append(fields, fmt.Sprintf("%s @%s", model, effort), keyframeContext(measurement, policy, fresh, replyMaxTokens...), keyframeMode(tier))
	if assets.BuildVersion != "" {
		fields = append(fields, assets.BuildVersion)
	}
	return "[hs " + joinKeyframeFields(fields) + "]"
}

func keyframeContext(measurement seam.ContextWindowMeasurement, policy contextbudget.Policy, fresh bool, replyMaxTokens ...int64) string {
	estimated := measurement.Status == "estimated" || measurement.WindowSource == seam.ContextWindowSourcePlannedRequest
	// Input above the window still renders: an over-full context is exactly
	// what the reader needs to see. Only missing usage is unknown.
	if !measurement.HasUsage() || measurement.InputTokens == nil || measurement.WindowTokens == nil ||
		*measurement.InputTokens < 0 || *measurement.WindowTokens <= 0 {
		if measurement.Reason == "no_request_observed" {
			if fresh {
				return "ctx 0%"
			}
			return "ctx no request yet"
		}
		return "ctx ?"
	}
	replyMax := int64(0)
	if len(replyMaxTokens) > 0 {
		replyMax = replyMaxTokens[0]
	}
	budget := policy.ForWindow(contextbudget.LimitWindow(*measurement.WindowTokens, measurement.ConfiguredWindowTokens), replyMax)
	percent, ok := budget.Percent(*measurement.InputTokens)
	if !ok {
		return "ctx ?"
	}
	usable := compactKeyframeTokens(budget.UsableTokens)
	if measurement.WindowSource == seam.ContextWindowSourcePlannedRequest {
		input := "estimated input"
		if measurement.Status == seam.ContextStatusObserved {
			input = "observed input"
		}
		return fmt.Sprintf("ctx ~%d%% used of %s usable (planned window; %s)", int(percent), usable, input)
	}
	if measurement.Reason == ReasonObservationPredatesCheckpoint && measurement.Status == seam.ContextStatusEstimated {
		// The chat was compacted after its last counted request: this is the
		// size of the compacted request, not the old count.
		return fmt.Sprintf("ctx ~%d%% used of %s usable (estimated after compaction)", int(percent), usable)
	}
	if estimated {
		// Input came from an earlier request (another model, or one without
		// complete usage) or from Gormlin's local estimate; say so.
		return fmt.Sprintf("ctx ~%d%% used of %s usable", int(percent), usable)
	}
	return fmt.Sprintf("ctx %d%% used of %s usable", int(percent), usable)
}

func previousKeyframeAt(history seam.Transcript) time.Time {
	if history.Recovery != nil && history.Recovery.Previous != nil && !history.Recovery.Previous.LastMessageAt.IsZero() {
		return history.Recovery.Previous.LastMessageAt
	}
	if len(history.Entries) > 0 {
		return history.Entries[len(history.Entries)-1].CreatedAt
	}
	return time.Time{}
}

// keyframeMode names the tier the tool gate will enforce for this turn. An
// unresolved tier is "?": the gate refuses every tool then, so naming a mode
// would be a lie.
func keyframeMode(tier seam.PermissionTier) string {
	if !tier.Valid() {
		return "mode:?"
	}
	return "mode:" + string(tier)
}

func keyframeDelta(elapsed time.Duration) string {
	if elapsed < 0 {
		elapsed = 0
	}
	seconds := int64(elapsed / time.Second)
	if seconds < 60 {
		return fmt.Sprintf("+%ds", seconds)
	}
	minutes := seconds / 60
	if minutes < 60 {
		return fmt.Sprintf("+%dm", minutes)
	}
	return fmt.Sprintf("+%dh%dm", minutes/60, minutes%60)
}

func compactKeyframeTokens(tokens int64) string {
	if tokens < 1000 {
		return fmt.Sprintf("%d", tokens)
	}
	return fmt.Sprintf("%dk", tokens/1000)
}

func joinKeyframeFields(fields []string) string {
	return strings.Join(fields, " | ")
}
