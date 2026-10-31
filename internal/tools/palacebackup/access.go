// W-native; no quarry provenance.
//
// access.go builds the access request for a decoded palace_backup action and
// asks the face gate before any service method runs
// (docs/contracts/palace-face-access.md section 4). Class table:
//
//	backup, rehearse  write on every named database (databases[])
//	restore           write on every database the recorded set names
//	verify            read on every database the recorded set names
//	list              read on every database a list call would disclose
//
// restore, verify and list carry a set_id or an optional database filter, not
// database names, so the set's databases come from a read-only set-record lookup
// (internal/palace/backup_set_lookup.go). Each list summary names ALL of its
// set's databases, so a list filtered by database X discloses the co-members
// of every set that names X, and an unfiltered list discloses every recorded
// set; the request covers all of them. The lookup is only consulted when a
// gate is on ctx, and a service that cannot answer it fails closed.
package palacebackup

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SetLookup is the read-only set-record lookup *palace.Store provides. It is kept
// as its own interface, asserted on the service, so seam.PalaceBackupService
// is not widened.
type SetLookup interface {
	// BackupSetDatabases returns the databases a recorded set names, or the
	// backup leaf's own typed not-found refusal.
	BackupSetDatabases(ctx context.Context, setID string) ([]string, error)
	// BackupListDatabases returns every database a list call with this
	// optional database filter would disclose.
	BackupListDatabases(ctx context.Context, database string) ([]string, error)
}

// lookupFor returns the set lookup, or nil when no gate is on ctx (in-app
// dispatch needs no resolution). A gated call whose service cannot resolve
// sets is refused: the family cannot say which databases it would touch.
func lookupFor(ctx context.Context, service seam.PalaceBackupService) (SetLookup, error) {
	if seam.PalaceGateFrom(ctx) == nil {
		return nil, nil
	}
	lookup, ok := service.(SetLookup)
	if !ok {
		return nil, unavailable("this Palace backup service cannot resolve a set's databases, so access to it cannot be checked")
	}
	return lookup, nil
}

func describeMutation(ctx context.Context, service seam.PalaceBackupService, p mutationRequest) (seam.PalaceAccessRequest, error) {
	m := p.request()
	req := seam.PalaceAccessRequest{Family: FamilyName, Action: m.Action, Class: seam.PalaceAccessClassWrite}
	switch m.Action {
	case actionBackup, actionRehearse:
		req.Databases = append([]string(nil), m.Databases...)
	case actionRestore:
		lookup, err := lookupFor(ctx, service)
		if err != nil {
			return seam.PalaceAccessRequest{}, err
		}
		if lookup != nil {
			if req.Databases, err = lookup.BackupSetDatabases(ctx, m.SetID); err != nil {
				return seam.PalaceAccessRequest{}, serviceError(err)
			}
		}
	default:
		return seam.PalaceAccessRequest{}, invalid("unknown Palace backup action")
	}
	return req, nil
}

func describeVerify(ctx context.Context, service seam.PalaceBackupService, p verifyRequest) (seam.PalaceAccessRequest, error) {
	if p.Action != actionVerify {
		return seam.PalaceAccessRequest{}, invalid("unknown Palace backup action")
	}
	req := seam.PalaceAccessRequest{Family: FamilyName, Action: p.Action, Class: seam.PalaceAccessClassRead}
	lookup, err := lookupFor(ctx, service)
	if err != nil {
		return seam.PalaceAccessRequest{}, err
	}
	if lookup != nil {
		if req.Databases, err = lookup.BackupSetDatabases(ctx, p.query().SetID); err != nil {
			return seam.PalaceAccessRequest{}, serviceError(err)
		}
	}
	return req, nil
}

func describeList(ctx context.Context, service seam.PalaceBackupService, p listRequest) (seam.PalaceAccessRequest, error) {
	if p.Action != actionList {
		return seam.PalaceAccessRequest{}, invalid("unknown Palace backup action")
	}
	req := seam.PalaceAccessRequest{Family: FamilyName, Action: p.Action, Class: seam.PalaceAccessClassRead}
	lookup, err := lookupFor(ctx, service)
	if err != nil {
		return seam.PalaceAccessRequest{}, err
	}
	if lookup != nil {
		if req.Databases, err = lookup.BackupListDatabases(ctx, p.query().Database); err != nil {
			return seam.PalaceAccessRequest{}, serviceError(err)
		}
	}
	return req, nil
}

// authorize asks the gate (if any) about one described action. A refusal is
// returned exactly as the gate worded it; a describe failure is returned as it
// happened.
func authorize(ctx context.Context, req seam.PalaceAccessRequest, describeErr error) error {
	if describeErr != nil {
		slog.DebugContext(ctx, "Palace access request could not be described", "module", "tools", "family", FamilyName, "error", describeErr)
		return describeErr
	}
	slog.DebugContext(ctx, "Palace access request", "module", "tools", "family", req.Family, "action", req.Action, "class", req.Class, "databases", req.Databases)
	if err := seam.AuthorizePalace(ctx, req); err != nil {
		slog.DebugContext(ctx, "Palace access refused", "module", "tools", "family", req.Family, "action", req.Action, "class", req.Class, "databases", req.Databases, "error", err)
		return err
	}
	return nil
}
