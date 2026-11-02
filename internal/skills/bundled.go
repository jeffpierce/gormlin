package skills

import (
	"context"
	"embed"
	"io/fs"
	"log/slog"
	"path"
)

//go:embed library
var libraryFS embed.FS

// BundledPrefix leads the Path of every skill shipped inside the binary. A
// bundled skill has no directory on disk, so it carries no relative resources.
const BundledPrefix = "bundled/"

// bundledSkills parses the embedded library. A bundled file that does not
// parse is a build defect: it is reported as a diagnostic like any broken
// skill and never hides the rest of the catalog.
func bundledSkills() ([]Skill, []Diagnostic) {
	entries, err := fs.ReadDir(libraryFS, "library")
	if err != nil {
		return nil, []Diagnostic{{Path: BundledPrefix, Code: "bundled_unreadable", Cause: "The embedded skill library could not be listed."}}
	}
	var found []Skill
	var diagnostics []Diagnostic
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		source := path.Join("library", entry.Name(), "SKILL.md")
		virtual := BundledPrefix + entry.Name() + "/SKILL.md"
		raw, readErr := libraryFS.ReadFile(source)
		if readErr != nil {
			diagnostics = append(diagnostics, Diagnostic{Path: virtual, Code: "skill_unreadable", Cause: "Embedded SKILL.md could not be read."})
			continue
		}
		skill, parsed, ok := parseSkill(virtual, BundledPrefix+entry.Name(), raw)
		diagnostics = append(diagnostics, parsed...)
		if ok {
			found = append(found, skill)
		}
	}
	return found, diagnostics
}

// logBundledOverride records the decision point where a configured skill
// replaces a bundled one of the same name.
func logBundledOverride(ctx context.Context, bundled, user Skill) {
	slog.Default().InfoContext(ctx, "skills: user skill overrides bundled skill", "module", "skills",
		"skill_name", user.Name, "bundled_path", bundled.Path, "user_path", user.Path,
		"bundled_sha256", bundled.SHA256, "user_sha256", user.SHA256)
}
