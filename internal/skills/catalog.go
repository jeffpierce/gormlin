package skills

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Skill is a parsed SKILL.md file. FullText and Body preserve their original
// UTF-8 bytes; relative resources resolve from Directory.
type Skill = seam.SkillDefinition
type Diagnostic = seam.SkillDiagnostic
type Catalog = seam.SkillCatalog

// Scan returns the bundled skills plus the exact SKILL.md files from configured
// roots; configured skills replace a bundled one of the same name. Later roots replace
// earlier skills with the same name; traversal and result order are stable.
func Scan(ctx context.Context, roots []string) (Catalog, error) {
	catalog := Catalog{Skills: []Skill{}}
	selected := make(map[string]Skill)
	bundled, bundledDiagnostics := bundledSkills()
	catalog.Diagnostics = append(catalog.Diagnostics, bundledDiagnostics...)
	for _, skill := range bundled {
		selected[skill.Name] = skill
	}
	for _, root := range roots {
		if err := ctx.Err(); err != nil {
			return catalog, err
		}
		skills, diagnostics := scanRoot(ctx, root)
		catalog.Diagnostics = append(catalog.Diagnostics, diagnostics...)
		if err := ctx.Err(); err != nil {
			return catalog, err
		}
		for _, skill := range skills {
			if previous, exists := selected[skill.Name]; exists {
				if strings.HasPrefix(previous.Path, BundledPrefix) {
					logBundledOverride(ctx, previous, skill)
				}
				catalog.Diagnostics = append(catalog.Diagnostics, Diagnostic{
					Path: previous.Path, Code: "shadowed_skill", Cause: "A later configured root supplied a skill with the same name.",
				})
			}
			selected[skill.Name] = skill
		}
	}
	for _, skill := range selected {
		catalog.Skills = append(catalog.Skills, skill)
	}
	sort.Slice(catalog.Skills, func(i, j int) bool {
		if catalog.Skills[i].Name != catalog.Skills[j].Name {
			return catalog.Skills[i].Name < catalog.Skills[j].Name
		}
		return catalog.Skills[i].Path < catalog.Skills[j].Path
	})
	sort.Slice(catalog.Diagnostics, func(i, j int) bool {
		a, b := catalog.Diagnostics[i], catalog.Diagnostics[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Code != b.Code {
			return a.Code < b.Code
		}
		return a.Cause < b.Cause
	})
	catalog.Digest = digestCatalog(catalog.Skills)
	return catalog, nil
}

type digestSkill struct {
	Name, Description, License, Compatibility, AllowedTools string
	Metadata                                                map[string]string
	Path, Directory, SHA256                                 string
}

func digestCatalog(skills []Skill) string {
	rows := make([]digestSkill, 0, len(skills))
	for _, skill := range skills {
		rows = append(rows, digestSkill{skill.Name, skill.Description, skill.License,
			skill.Compatibility, skill.AllowedTools, skill.Metadata, skill.Path, skill.Directory, skill.SHA256})
	}
	encoded, _ := json.Marshal(rows)
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}
