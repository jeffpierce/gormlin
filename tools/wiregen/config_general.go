package main

import (
	"maps"
	"strings"
)

// Keep the General settings wire declarations in their own generated file.
// Existing config imports keep working through its type re-exports.
func (b *built) renderConfig(shared map[string]string) (config, general string) {
	main := *b
	main.decls = maps.Clone(b.decls)
	settings := built{surface: b.surface, decls: map[string]string{}}
	names := []string{"GeneralPatch", "GeneralSettings", "OnboardingPreference", "PageAccessibilityPolicy"}
	settings.surface.Roots = names
	for _, name := range names {
		settings.decls[name] = main.decls[name]
		delete(main.decls, name)
	}
	for _, name := range []string{"ContextCompactionSettings", "PermissionTier"} {
		settings.decls[name] = shared[name]
	}
	headerText := header(main.surface)
	list := strings.Join(names, ", ")
	link := "import type { " + list + " } from './configGeneral.gen';\n" +
		"export type { " + list + " };\n\n"
	return strings.Replace(main.render(shared), headerText, headerText+link, 1), settings.render(shared)
}
