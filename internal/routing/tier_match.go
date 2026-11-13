package routing

import (
	"path"
	"strings"

	"github.com/jeffpierce/gormlin/contracts/catalog"
)

// matchTierRow finds the tier-map row for one canonical model name. A row
// matches when its family pattern matches the whole name, or the name up to a
// "-" or "." that continues it (row "gemma-4" matches "gemma-4-31b-it", row
// "mistral-medium-3" matches "mistral-medium-3.5"); a row with a vendor
// matches only a model whose host prefix names that vendor (or that has no
// prefix: a direct route). The most specific match wins: for a flash-named
// model a flash row first (the project lead: flash-named models are level 0 unless the
// vendor claims big-class parity, which its own flash row then says), then the
// longest family, then file order. The returned strength orders two models
// of one vendor at one level: a row naming the model exactly beats a prefix
// or pattern match (gpt-6-luna over gpt-6-luna-pro, gemini-3.8-flash over a
// model only the *flash* row places), then the longer row; two exact matches
// tie and the listing order decides.
func matchTierRow(name ModelName) (catalog.ModelTierRow, bool) {
	row, strength := matchTierRowStrength(name)
	return row, strength >= 0
}

func matchTierRowStrength(name ModelName) (catalog.ModelTierRow, int) {
	rows, err := catalog.ModelTierRows()
	if err != nil {
		return catalog.ModelTierRow{}, -1
	}
	flashNamed := strings.Contains(name.Name, "flash")
	best, bestScore := catalog.ModelTierRow{}, -1
	for _, row := range rows {
		if row.Vendor != "*" && name.HostVendor != "" && row.Vendor != name.HostVendor {
			continue
		}
		if !familyMatches(row.Family, name.Name) {
			continue
		}
		score := len(strings.ReplaceAll(row.Family, "*", ""))
		if flashNamed && strings.Contains(row.Family, "flash") {
			score += 1000
		}
		if score > bestScore {
			best, bestScore = row, score
		}
	}
	if bestScore >= 0 && best.Family == name.Name {
		bestScore = 10000 // the row names this model exactly; exact matches tie (listing order decides)
	}
	return best, bestScore
}

func familyMatches(pattern, name string) bool {
	for _, candidate := range []string{pattern, pattern + "-*", pattern + ".*"} {
		if ok, _ := path.Match(candidate, name); ok {
			return true
		}
	}
	return false
}
