package palace

import "github.com/jeffpierce/gormlin/internal/seam"

// keepStoredFields applies the omitted-field rule of an update: a keywords,
// tags or foundational the caller left out (Keep*) takes the stored value, so
// an archive flip cannot wipe them; one the caller sent (including an explicit
// empty list or false) replaces it. A missing entry is left to
// saveMemoryCandidate's not-found. The returned key/values go on the
// "palace memory mutation" log: keywords, tags and foundational = kept|replaced.
func keepStoredFields(in *seam.PalaceMemoryMutation, current *Memory) []any {
	mode := func(keep bool) string {
		if keep {
			return "kept"
		}
		return "replaced"
	}
	out := []any{"keywords", mode(in.KeepKeywords), "tags", mode(in.KeepTags), "foundational", mode(in.KeepFoundational)}
	if current == nil {
		return out
	}
	if in.KeepKeywords {
		in.Memory.Keywords = append([]string(nil), current.Keywords...)
	}
	if in.KeepTags {
		in.Memory.Tags = append([]string(nil), current.Tags...)
	}
	if in.KeepFoundational {
		in.Memory.Foundational = current.Foundational
	}
	return out
}
