package tools

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/pathid"
)

// What a move or a copy takes along can be read where it is put, so the rules on
// reading have to allow it where it comes from. The same call is asked about
// both (toolperm.Request.Reads), so an Ask is one card. It makes no difference
// that a rule closes the new place too.

// takenAlong are the scopes a call takes something from, nil for any call but a
// move. A link that moves takes nothing along, for it is read by where it leads:
// linked is that place when the move goes to another file system and copies it.
func takenAlong(ctx context.Context, family, action string, args map[string]any, resource Resource, roots []string) (reads, linked []string) {
	if family != "fs" || action != "move" || resource.Kind != "path" {
		return nil, nil
	}
	source, place := lexicalIn(ctx, resource.Primary, roots), recordedPlace(ctx, resource.Primary, roots)
	link := place.actsOnLink()
	if place == nil && actsOnLinks(family, action, args)[0] {
		info, err := os.Lstat(source)
		link = err == nil && onlyLink(source, info)
	}
	if !link {
		from := Resource{Kind: resource.Kind, Primary: resource.Primary}
		if reads = decidedScopes(ctx, from, roots); reads == nil {
			reads = permissionScopes(from, roots)
		}
		return reads, nil
	}
	if !OtherVolume(source, lexicalIn(ctx, resource.Secondary, roots)) {
		return nil, nil
	}
	switch {
	case place == nil:
		linked = []string{"path:" + scopePath(source, nil)}
	case place.real != nil:
		linked = []string{"path:" + place.real.path}
	}
	return linked, linked
}

// OtherVolume reports a move between two file systems, which makes a copy. When
// that cannot be told, the move itself shows it.
func OtherVolume(source, destination string) bool {
	to := filepath.Dir(destination)
	for filepath.Dir(to) != to {
		if _, err := os.Stat(to); err == nil {
			break
		}
		to = filepath.Dir(to)
	}
	same, err := pathid.SameVolume(filepath.Dir(source), to)
	if err != nil {
		slog.Debug("fs move file systems not compared", "module", "tools", "cause", err, "effect", "a copy to another one is decided when the move finds it")
	}
	return err == nil && !same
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
