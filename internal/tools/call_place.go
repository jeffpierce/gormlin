package tools

import (
	"context"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/pathid"
	"github.com/jeffpierce/gormlin/internal/toolperm"
)

// CallPlace is where a path of an fs call led when the operator's rules decided
// the call. It is recorded before the rules are asked, they are matched with
// exactly these places, and a tool works on nothing else (OpenDecided, the walk
// of a list or search). The Project tier's read boundary records the same
// (decideOn).
type CallPlace struct {
	Path string      // links followed; under Folder when nothing is there
	Info os.FileInfo // what was there, nil for nothing
	// Folder is the nearest folder above Path that existed.
	Folder     string
	FolderInfo os.FileInfo

	lexical string // as the tool names it
	named   bool   // the system named Path by an open handle
	// folderNamed is named for Folder. change is set when the call changes
	// files: the same place as the Project tier's folders keep it.
	folderNamed bool
	change      *decidedPlace
	call        *walkCall
	paths       []string // every path of the decision; a move has two
	held        []toolperm.HeldPath
	reads       []string // the scopes the call takes something from
	// undecided: no decision was made about it, so the rules are asked when it
	// is opened.
	undecided bool
}

// ReadRulePermission is a refusal that keeps a call to what the operator's
// rules decided about.
const ReadRulePermission = "operator_permission_rules"

const readRuledOutWords = " leads to a place the operator's permission rules do not allow"

// decidePlaces has a call that a path rule can decide, and that has no
// boundary, record where every path it names leads.
func decidePlaces(ctx context.Context, family, action string, args map[string]any, resource Resource, roots []string) {
	call := walkCallFrom(ctx)
	if call == nil || resource.Kind != "path" || ReadBoundaryFrom(ctx) != nil {
		return
	}
	unfollowed := actsOnLinks(family, action, args)
	if !HasPathRules(ctx) {
		return
	}
	known := len(call.places)
	mutates := ActionClass(family, action) != ActionRead
	for i, raw := range resource.paths() {
		if lexical := lexicalScope(raw, roots); lexical != "" && call.placeOf(lexical) == nil {
			place := placeAt(lexical)
			if mutates {
				place.decideEntry(unfollowed[i])
			}
			call.places = append(call.places, place) // one call has one decision about a path
		}
	}
	paths, held := call.decidedPaths(resource, roots), decidedHeld(ctx, resource, roots)
	reads, _ := takenAlong(ctx, family, action, args, resource, roots)
	for _, place := range call.places[known:] {
		place.call, place.paths, place.held, place.reads = call, paths, held, reads
	}
}

func (r Resource) paths() []string {
	if r.Secondary == "" {
		return []string{r.Primary}
	}
	return []string{r.Primary, r.Secondary}
}

// decidedPaths are the real paths the rules must be matched with, one for every
// path of the call; nil when none was recorded.
func (c *walkCall) decidedPaths(resource Resource, roots []string) []string {
	if c == nil || len(c.places) == 0 {
		return nil
	}
	var paths []string
	for _, raw := range resource.paths() {
		if place := c.placeOf(lexicalScope(raw, roots)); place != nil {
			paths = append(paths, matchedPaths(place)...)
		} else {
			paths = append(paths, scopePath(raw, roots))
		}
	}
	return paths
}

func (c *walkCall) placeOf(lexical string) *CallPlace {
	if c != nil && lexical != "" {
		for _, place := range c.places {
			if samePath(place.lexical, lexical) {
				return place
			}
		}
	}
	return nil
}

// placeToOpen is the recorded place of path, or where it leads now for one the
// decision did not name.
func (c *walkCall) placeToOpen(path string) *CallPlace {
	place := c.placeOf(path)
	if place == nil {
		place = placeAt(path)
		place.call, place.paths, place.undecided = c, []string{place.Path}, true
	}
	return place
}

// CallPlaceOf is the recorded place of path, which the tool names in full; nil
// when no path rule can decide the call or a read boundary holds it.
func CallPlaceOf(ctx context.Context, path string) *CallPlace {
	return walkCallFrom(ctx).placeOf(filepath.Clean(path))
}

// lexicalScope is raw as the fs tools name it, links not followed; empty when
// that depends on more than the call.
func lexicalScope(raw string, roots []string) string {
	if !filepath.IsAbs(raw) {
		if len(roots) == 0 {
			return ""
		}
		raw = filepath.Join(roots[0], raw)
	}
	return filepath.Clean(raw)
}

// placeAt looks where path leads. The path and the identity of what is there
// come from one handle, so a swap in between cannot pair one file's path with
// another file.
func placeAt(path string) *CallPlace {
	p := &CallPlace{lexical: path, named: true}
	at, rest := systemName(path), ""
	for {
		real, info := p.look(at)
		if info != nil {
			p.Path = filepath.Join(real, rest)
			if rest != "" {
				p.Folder, p.FolderInfo, p.folderNamed = real, info, p.named
				return p
			}
			p.Info = info
			break
		}
		if filepath.Dir(at) == at {
			p.Path, p.Folder = path, at
			return p
		}
		at, rest = filepath.Dir(at), filepath.Join(filepath.Base(at), rest)
	}
	folder := CallPlace{named: true}
	p.Folder = filepath.Dir(p.Path)
	_, p.FolderInfo = folder.look(p.Folder)
	p.folderNamed = folder.named
	return p
}

func (p *CallPlace) look(path string) (string, os.FileInfo) {
	real, info, err := pathid.Look(path)
	if err == nil {
		return real, info
	}
	if info = folderIdentity(path); info != nil { // it can be seen and not opened, or not be named
		p.named = false
		return scopePath(path, nil), info
	}
	return "", nil
}

// holds reports whether an open file is what the call was decided about.
// allowed asks the rules again, about what is there now.
func (p *CallPlace) holds(file *os.File, allowed func(now os.FileInfo) bool) bool {
	info, err := file.Stat()
	if err != nil {
		return false
	}
	real, err := finalPathOf(file)
	return p.is(real, err, info, allowed)
}

func (p *CallPlace) is(real string, unnamed error, info os.FileInfo, allowed func(now os.FileInfo) bool) bool {
	if unnamed != nil || real != p.Path {
		// Only a file the system did not name before either can be known by its
		// identity alone.
		if p.named || p.Info == nil || !os.SameFile(p.Info, info) || scopePath(p.Path, nil) != p.Path {
			return false
		}
	}
	if p.undecided {
		return allowed(info)
	}
	return sameEntry(p.Info, info) || p.savedAnew(info, allowed)
}

// savedAnew is a file another program put in the place of the decided one, as
// many editors save: in the same folder and still allowed by the rules, it is
// the file the decision meant.
func (p *CallPlace) savedAnew(now os.FileInfo, allowed func(now os.FileInfo) bool) bool {
	plain := func(info os.FileInfo) bool { return info == nil || info.Mode().Type()&^fs.ModeIrregular == 0 }
	if !plain(p.Info) || !plain(now) || !sameEntry(p.FolderInfo, folderIdentity(p.Folder)) || !allowed(now) {
		return false
	}
	slog.Info("tool file replaced since the permission decision was decided again", "module", "tools", "receipt", true,
		"operation_id", p.call.operation, "action", p.call.action, "decision", "allowed",
		"cause", "another program replaced the file in the same folder", "path", boundedTarget(p.Path))
	return true
}

// OpenDecided opens path for reading when it still leads to the file the rules
// decided about. A refusal is a nil file and nil error. Without a path rule
// that can decide the call it is os.Open.
func OpenDecided(ctx context.Context, path string) (*os.File, ReadVerdict, error) {
	if !HasPathRules(ctx) {
		file, err := os.Open(path)
		return file, ReadVerdict{Allowed: true, Path: path}, err
	}
	call := walkCallFrom(ctx)
	place := call.placeToOpen(filepath.Clean(path))
	file, err := os.Open(path)
	if err != nil {
		return nil, ReadVerdict{Path: place.Path}, err
	}
	if place.holds(file, place.allowedNow) {
		return file, ReadVerdict{Allowed: true, Path: place.Path}, nil
	}
	_ = file.Close()
	return nil, place.refusal(path), nil
}
