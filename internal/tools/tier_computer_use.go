package tools

import (
	"slices"
	"strings"
)

// ComputerUseFamily is the one tool family only configured holders may use.
const ComputerUseFamily = "computer_use"

const computerUseHolderPrefix = "computer_use is held by "

// ComputerUseHolderRefusal is the one holder decision. The tier policy applies
// it at admission and the computer_use handler applies it again before the
// desktop runs; both name the holders in the cause. It returns "" when agent
// holds computer_use.
func ComputerUseHolderRefusal(holders []string, agent string) string {
	if agent != "" && slices.Contains(holders, agent) {
		return ""
	}
	if len(holders) == 0 {
		return computerUseHolderPrefix + "no agent (the holder list in Gormlin's configuration is empty)"
	}
	return computerUseHolderPrefix + strings.Join(holders, ", ")
}

// computerUseHolderDecision refuses every agent that is not a configured
// holder, at every permission tier. A missing holder source is a refusal with
// that cause, never a guess. ok is true when the agent is a holder and the
// tier decision should proceed.
func (p TierPolicy) computerUseHolderDecision(agent string) (decision Decision, ok bool) {
	if p.ComputerUseHolders == nil {
		return Decision{Reason: computerUseHolderPrefix + "no agent (the holder list is unavailable)"}, false
	}
	if reason := ComputerUseHolderRefusal(p.ComputerUseHolders(), agent); reason != "" {
		return Decision{Reason: reason}, false
	}
	return Decision{}, true
}
