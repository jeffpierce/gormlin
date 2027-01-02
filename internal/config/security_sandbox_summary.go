package config

import (
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// sandboxChangeLines is the approval card's exact before/after for every agent
// row a security replacement adds, removes or changes, and nothing else. An
// absent row is spelled out as what the agent gets instead, so an explicit os
// row and no row are never confused.
func sandboxChangeLines(before, after []seam.AgentSandbox) []string {
	from, to := sandboxRows(before), sandboxRows(after)
	agents := map[string]bool{}
	for agent, row := range from {
		if to[agent] != row {
			agents[agent] = true
		}
	}
	for agent, row := range to {
		if from[agent] != row {
			agents[agent] = true
		}
	}
	ids := make([]string, 0, len(agents))
	for agent := range agents {
		ids = append(ids, agent)
	}
	sort.Strings(ids)
	lines := make([]string, 0, len(ids))
	for _, agent := range ids {
		line := fmt.Sprintf("sandbox %q: %s => %s", agent, sandboxSide(agent, from), sandboxSide(agent, to))
		if agent == "*" {
			line += " (applies to every agent without its own row)"
		}
		lines = append(lines, line)
	}
	return lines
}

func sandboxRows(rows []seam.AgentSandbox) map[string]seam.AgentSandbox {
	byAgent := make(map[string]seam.AgentSandbox, len(rows))
	for _, row := range rows {
		byAgent[row.Agent] = row
	}
	return byAgent
}

// sandboxSide describes one agent's row on one side of the change.
func sandboxSide(agent string, rows map[string]seam.AgentSandbox) string {
	if row, ok := rows[agent]; ok {
		return "explicit " + sandboxEffect(row)
	}
	if wild, ok := rows["*"]; ok && agent != "*" {
		return `no row, inherits the "*" row: ` + sandboxEffect(wild)
	}
	return "no row, default " + sandboxEffect(seam.AgentSandbox{Mode: seam.SandboxOS})
}

// sandboxEffect names the mode and what it does at Full access: the os
// sandbox is lifted there (commands run on the host), a container is not.
func sandboxEffect(row seam.AgentSandbox) string {
	if row.Mode == seam.SandboxContainer {
		return fmt.Sprintf("container image %q (still confined at Full access)", row.Image)
	}
	return fmt.Sprintf("%s (Full access runs on the host, unconfined)", row.Mode)
}
