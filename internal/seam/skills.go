package seam

// SkillDefinition is one captured SKILL.md. The host owns its source bytes and
// digest; tools and providers project this value without rereading live files.
type SkillDefinition struct {
	Name          string            `json:"name"`
	Description   string            `json:"description"`
	License       string            `json:"license,omitempty"`
	Compatibility string            `json:"compatibility,omitempty"`
	AllowedTools  string            `json:"allowed_tools,omitempty"`
	Metadata      map[string]string `json:"metadata,omitempty"`
	Path          string            `json:"path"`
	Directory     string            `json:"directory"`
	SHA256        string            `json:"sha256"`
	FullText      string            `json:"full_text"`
	Body          string            `json:"body"`
}

type SkillDiagnostic struct {
	Path  string `json:"path"`
	Code  string `json:"code"`
	Cause string `json:"cause"`
}

type SkillCatalog struct {
	Skills      []SkillDefinition `json:"skills"`
	Diagnostics []SkillDiagnostic `json:"diagnostics,omitempty"`
	Digest      string            `json:"digest"`
}

func CloneSkillCatalog(source *SkillCatalog) *SkillCatalog {
	if source == nil {
		return nil
	}
	result := *source
	result.Skills = append([]SkillDefinition{}, source.Skills...)
	result.Diagnostics = append([]SkillDiagnostic{}, source.Diagnostics...)
	for index := range result.Skills {
		if source.Skills[index].Metadata == nil {
			continue
		}
		result.Skills[index].Metadata = make(map[string]string, len(source.Skills[index].Metadata))
		for key, value := range source.Skills[index].Metadata {
			result.Skills[index].Metadata[key] = value
		}
	}
	return &result
}
