package message

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const skillIndexDescriptionRunes = 240

// skillsIndex tells the model which skills exist: one line each,
// name-sorted and byte-identical for an unchanged catalog so the provider's
// prompt cache holds. Bodies stay on demand through the introspect tool (skill_load). An empty
// catalog adds nothing.
func skillsIndex(catalog *seam.SkillCatalog) string {
	if catalog == nil || len(catalog.Skills) == 0 {
		return ""
	}
	skills := append([]seam.SkillDefinition(nil), catalog.Skills...)
	sort.Slice(skills, func(i, j int) bool { return skills[i].Name < skills[j].Name })
	var b strings.Builder
	b.WriteString("Skills available to you (load one with the introspect tool, {\"action\":\"skill_load\",\"name\":\"<name>\"}, before doing the work it covers):")
	for _, skill := range skills {
		b.WriteString("\n- ")
		b.WriteString(skill.Name)
		if description := oneLine(skill.Description, skillIndexDescriptionRunes); description != "" {
			b.WriteString(": ")
			b.WriteString(description)
		}
	}
	return b.String()
}

func oneLine(text string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	return string([]rune(text)[:limit-1]) + "…"
}
