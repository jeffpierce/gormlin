//go:build windows && cgo

package computeruse

func nativeDefaultTextTarget(elements []Element) string {
	chosen := ""
	bestRank := 4
	for _, element := range elements {
		if !hasTextPattern(element) {
			continue
		}
		rank := 3
		if element.Role == "edit" || element.Role == "document" {
			rank = 2
			if element.Focused && (element.ReadOnly == nil || !*element.ReadOnly) {
				rank = 1
			}
		} else if element.Role == "statusbar" {
			continue
		}
		if rank < bestRank {
			chosen = element.ID
			bestRank = rank
		}
	}
	return chosen
}

func hasTextPattern(element Element) bool {
	for _, pattern := range element.Patterns {
		if pattern == "text" {
			return true
		}
	}
	return false
}
