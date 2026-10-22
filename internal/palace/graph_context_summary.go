// ported from gormlin-app internal/palace/graph_context.go (nodesSummary, truncateStr) @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: nodesSummary and truncateStr are split into their own
// file per CLAUDE.md's 300-line rule and renamed graphContextNodeSummary /
// truncateGraphContextStr, scoped to this contract, so they cannot collide
// with a same-named helper another leaf declares. nodesSummary's outEdges/
// inEdges map lookups become View.OutEdges/InEdges reads, filtered to
// semantic-class rows by the same crosslinkSemanticEdges helper graph_context.go
// uses, so a citation or similarity row never inflates a node's connection
// count or type list.
// divergences: none beyond the type-seam adaptation above; the "{subject} |
// N connections | avg {strength:.2f} | >type,<type" format ports unchanged.
package palace

import "fmt"

// graphContextNodeSummary creates a summary string for a graph node.
// Format: "{subject} | N connections | avg {strength:.2f} | >type,<type"
func graphContextNodeSummary(view View, mem Memory) string {
	subj := mem.Subject
	if subj == "" {
		subj = truncateGraphContextStr(mem.Content, 40)
	}

	outTypes := make(map[string]bool)
	inTypes := make(map[string]bool)
	var totalStrength float64
	connectionCount := 0

	for _, e := range crosslinkSemanticEdges(view.OutEdges(mem.ID)) {
		outTypes[e.RelationType] = true
		totalStrength += e.Strength
		connectionCount++
	}
	for _, e := range crosslinkSemanticEdges(view.InEdges(mem.ID)) {
		inTypes[e.RelationType] = true
		totalStrength += e.Strength
		connectionCount++
	}

	avgStrength := 0.0
	if connectionCount > 0 {
		avgStrength = totalStrength / float64(connectionCount)
	}

	allTypes := make(map[string]bool)
	for t := range outTypes {
		allTypes[t] = true
	}
	for t := range inTypes {
		allTypes[t] = true
	}

	typeStr := ""
	for t := range allTypes {
		if typeStr != "" {
			typeStr += ","
		}
		isOut, isIn := outTypes[t], inTypes[t]
		switch {
		case isOut && isIn:
			typeStr += "<>" + t
		case isOut:
			typeStr += ">" + t
		default:
			typeStr += "<" + t
		}
	}

	return fmt.Sprintf("%s | %d connections | avg %.2f | %s", subj, connectionCount, avgStrength, typeStr)
}

// truncateGraphContextStr shortens s to maxLen, appending "..." if truncated.
func truncateGraphContextStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return s[:maxLen]
	}
	return s[:maxLen-3] + "..."
}
