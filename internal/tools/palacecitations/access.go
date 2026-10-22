// W-native; no quarry provenance.
//
// access.go builds the access request for a decoded palace_citations call and
// asks the face gate before the projection runs
// (docs/contracts/palace-face-access.md section 4). Class table: every action
// is a read, on databases[] and on the queried database. The request is built
// from the seam query decodeQuery produced, which is what the service executes.
//
// Citation recognition and out_of_scope counts use the projection's exact
// face-visible vocabulary (seam.PalaceVisible). The projection includes that
// vocabulary in its build identity; this family authorizes explicit scope.
package palacecitations

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func describe(q seam.PalaceCitationsQuery) (seam.PalaceAccessRequest, error) {
	switch q.Action {
	case actionForward, actionBacklinks:
		names := append([]string(nil), q.Databases...)
		if q.Database != "" {
			names = append(names, q.Database)
		}
		return read(q.Action, unique(names)), nil
	case actionStats, actionDrift:
		return read(q.Action, unique(q.Databases)), nil
	}
	return seam.PalaceAccessRequest{}, invalid("unknown Palace citations action")
}

func read(action string, databases []string) seam.PalaceAccessRequest {
	return seam.PalaceAccessRequest{Family: FamilyName, Action: action, Class: seam.PalaceAccessClassRead, Databases: databases}
}

// unique keeps first-seen order and drops repeats. The projection itself is
// the authority on duplicate scope entries; the gate only needs each name once.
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

// authorize asks the gate (if any) about the decoded query. A refusal is
// returned exactly as the gate worded it.
func authorize(ctx context.Context, q seam.PalaceCitationsQuery) error {
	req, err := describe(q)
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
