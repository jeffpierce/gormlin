package tools

import (
	"context"
	"os"
)

// What a move or a copy takes along can be read where it is put, so the rules on
// reading have to allow it where it comes from. The same call is asked about
// both (toolperm.Request.Reads), so an Ask is one card. It makes no difference
// that a rule closes the new place too.

// takenAlong are the scopes a call takes something from, nil for any call but a
// move. A link that moves takes nothing along, for it is read by where it leads.
func takenAlong(ctx context.Context, family, action string, args map[string]any, resource Resource, roots []string) []string {
	if family != "fs" || action != "move" || resource.Kind != "path" {
		return nil
	}
	source, place := lexicalIn(ctx, resource.Primary, roots), recordedPlace(ctx, resource.Primary, roots)
	link := place.actsOnLink()
	if place == nil && actsOnLinks(family, action, args)[0] {
		info, err := os.Lstat(source)
		link = err == nil && onlyLink(source, info)
	}
	if link {
		return nil
	}
	from := Resource{Kind: resource.Kind, Primary: resource.Primary}
	if reads := decidedScopes(ctx, from, roots); reads != nil {
		return reads
	}
	return permissionScopes(from, roots)
}

// takenAway are the paths whose own entry a delete or a move removes or replaces.
func takenAway(ctx context.Context, family, action string, args map[string]any, resource Resource, roots []string) []string {
	copied, _ := args["copy"].(bool)
	if family != "fs" || resource.Kind != "path" || action != "delete" && (action != "move" || copied) {
		return nil
	}
	away := []string{lexicalIn(ctx, resource.Primary, roots)}
	if replaces, _ := args["overwrite"].(bool); action == "move" && replaces {
		away = append(away, lexicalIn(ctx, resource.Secondary, roots))
	}
	return away
}

// onlyLink reports an entry that leads to something else. A file of a cloud
// drive looks like a link and is the file itself.
func onlyLink(path string, info os.FileInfo) bool {
	if info == nil || !leadsElsewhere(info) {
		return false
	}
	target, err := os.Stat(path)
	return err != nil || !os.SameFile(target, info)
}

// lexicalIn is raw as the call's tool names it, links not followed.
func lexicalIn(ctx context.Context, raw string, roots []string) string {
	if boundary := ReadBoundaryFrom(ctx); boundary != nil {
		if lexical, err := boundary.lexicalPath(raw); err == nil {
			return lexical
		}
	}
	return lexicalScope(raw, roots)
}

// recordedPlace is what was recorded for a path of the call, nil for nothing.
func recordedPlace(ctx context.Context, raw string, roots []string) *decidedPlace {
	lexical := lexicalIn(ctx, raw, roots)
	if boundary := ReadBoundaryFrom(ctx); boundary != nil {
		return boundary.placeOf(lexical)
	}
	if place := walkCallFrom(ctx).placeOf(lexical); place != nil {
		return place.change
	}
	return nil
}
