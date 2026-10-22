// W-native; no quarry provenance.
//
// access.go builds the access request for a decoded palace_memory call and
// asks the face gate before any service method runs
// (docs/contracts/palace-face-access.md section 4). The request is built from
// the same decoded struct the handler executes, so the database the gate sees
// is the database the service acts on.
package palacememory

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// describe maps one decoded call to its access request. An action it does not
// know is an error: there is no default-allow branch.
func describe(p request) (seam.PalaceAccessRequest, error) {
	req := seam.PalaceAccessRequest{Family: FamilyName, Action: p.Action}
	switch p.Action {
	case "databases":
		// The catalog read names no database; the handler filters the answer
		// by visibility instead.
		req.Class = seam.PalaceAccessClassRead
	case "query", "get":
		req.Class = seam.PalaceAccessClassRead
		req.Databases = []string{p.Database}
	case "save", "delete":
		req.Class = seam.PalaceAccessClassWrite
		req.Databases = []string{p.Mutation().Database}
	default:
		return seam.PalaceAccessRequest{}, &Error{Code: seam.CodeProtocolUnqualified, Message: "unknown Palace memory action"}
	}
	return req, nil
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
