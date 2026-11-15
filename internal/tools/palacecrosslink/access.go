// Gormlin-native; nothing ported.
//
// access.go builds the access request for a decoded palace_crosslink call and
// asks the face gate before any service method runs. Class table: query and
// follow read; link and unlink write on BOTH endpoint databases. query names
// one database; follow names its database plus every database in databases[].
//
// The reader applies per-call PalaceVisible filtering before paging and totals,
// so a hidden foreign endpoint is neither returned nor counted.
package palacecrosslink

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func describe(p request) (seam.PalaceAccessRequest, error) {
	req := seam.PalaceAccessRequest{Family: FamilyName, Action: p.Action}
	switch p.Action {
	case "query":
		req.Class = seam.PalaceAccessClassRead
		req.Databases = []string{p.query().Database}
	case "follow":
		req.Class = seam.PalaceAccessClassRead
		follow := p.follow()
		req.Databases = unique(append([]string{follow.Database}, follow.Databases...))
	case "link", "unlink":
		req.Class = seam.PalaceAccessClassWrite
		// The decoder has already validated both endpoints. Describing access
		// must not mint a command ID before the actual mutation is built.
		req.Databases = unique([]string{*p.SourceDB, *p.TargetDB})
	default:
		return seam.PalaceAccessRequest{}, invalid("unknown Palace crosslink action")
	}
	return req, nil
}

// unique keeps first-seen order and drops repeats; the decoder already refuses
// a repeated databases[] entry, so this only merges database into databases[].
func unique(names []string) []string {
	seen := make(map[string]struct{}, len(names))
	out := make([]string, 0, len(names))
	for _, name := range names {
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	return out
}

// authorize asks the gate (if any) about the decoded call. A refusal is
// returned exactly as the gate worded it.
func authorize(ctx context.Context, p request) error {
	req, err := describe(p)
	if err != nil {
		return err
	}
	slog.DebugContext(ctx, "Palace access request", "module", "tools", "family", req.Family, "action", req.Action, "class", req.Class, "databases", req.Databases)
	if err := seam.AuthorizePalace(ctx, req); err != nil {
		slog.DebugContext(ctx, "Palace access refused", "module", "tools", "family", req.Family, "action", req.Action, "class", req.Class, "databases", req.Databases, "error", err)
		return err
	}
	return nil
}
