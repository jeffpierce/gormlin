// W-native; no quarry provenance.
//
// access_gate.go is the concrete seam.PalaceGate one face puts on every call's
// context (docs/contracts/palace-face-access.md section 4). A family asks it
// with the resolved typed operation before it calls any service method; this
// file decides from the face's ACTIVE access table, words the refusal, and
// writes one receipt line per database decided.
//
// Two design points carry the live-edit rule:
//
//   - The table the gate decides with is an immutable snapshot. The Server holds
//     the current one in an atomic pointer, an access-only edit swaps the
//     pointer (Server.SetAccess), and every call captures the snapshot ONCE at
//     its start. A call therefore decides coherently against one table, the
//     next call sees the new one, and no listener is rebound in between.
//   - The gate counts the decisions it was asked for during the call. The face
//     reads that count after the call (tools_call.go), because an access-aware
//     family that finished without asking is a gap the face can only detect,
//     not prevent: the effect has already happened by then.
package toolface

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// accessSnapshot is one validated access table and the configuration revision
// it came from. It is never mutated after it is published.
type accessSnapshot struct {
	access   seam.PalaceFaceAccess
	revision uint64
}

// PalaceAccessError is a gate refusal. Its text is what the caller reads in the
// tool result, so it names the face, the database and the fix; its code is
// seam.CodePalaceAccess.
type PalaceAccessError struct {
	FaceID   string
	Database string
	Family   string
	Action   string
	Class    seam.PalaceAccessClass
	Level    seam.PalaceAccessLevel
	// Detail replaces the level wording for a refusal that is not about a level
	// (an unknown class, or a write that named no database).
	Detail string
}

// Code returns the stable error code.
func (e *PalaceAccessError) Code() string { return seam.CodePalaceAccess }

// Error words the refusal like the contract's example:
// "Tool face 'codex' has read-only access to prime, so palace_memory save was
// refused. Change it in Admin > Integrations."
func (e *PalaceAccessError) Error() string {
	operation := strings.TrimSpace(e.Family + " " + e.Action)
	if e.Detail != "" {
		return fmt.Sprintf("%s: Tool face '%s' refused %s: %s. Change it in Admin > Integrations.",
			seam.CodePalaceAccess, e.FaceID, operation, e.Detail)
	}
	held := "read-only access to"
	if e.Level == seam.PalaceAccessNone {
		held = "no access to"
	}
	return fmt.Sprintf("%s: Tool face '%s' has %s %s, so %s was refused. Change it in Admin > Integrations.",
		seam.CodePalaceAccess, e.FaceID, held, e.Database, operation)
}

// callGate is the seam.PalaceGate for ONE tools/call. It is cheap and
// single-use: it pins the snapshot current when the call began and counts the
// decisions asked of it.
type callGate struct {
	faceID      string
	operationID string
	snap        *accessSnapshot
	log         *slog.Logger
	asked       atomic.Int32
}

// newCallGate pins the face's current access snapshot for one call.
func (s *Server) newCallGate(operationID string, log *slog.Logger) *callGate {
	return &callGate{faceID: s.opts.FaceID, operationID: operationID, snap: s.access.Load(), log: log}
}

// Decisions reports how many times a family asked this call's gate.
func (g *callGate) Decisions() int { return int(g.asked.Load()) }

// Authorize decides one resolved operation: every database it names must allow
// its class. The first refusing database is the error; every database still
// gets its own receipt line, so the log shows the whole decision.
func (g *callGate) Authorize(_ context.Context, req seam.PalaceAccessRequest) error {
	g.asked.Add(1)
	// g.log is the call's logger and already carries the operation id, face id,
	// family and action; the gate adds what only it knows.
	log := g.log.With("class", string(req.Class), "access_revision", g.snap.revision)

	if req.Class != seam.PalaceAccessClassRead && req.Class != seam.PalaceAccessClassWrite {
		return g.refuse(log, &PalaceAccessError{FaceID: g.faceID, Family: req.Family, Action: req.Action,
			Class: req.Class, Detail: fmt.Sprintf("the operation has no valid access class (%q)", string(req.Class))},
			"", "class-invalid")
	}
	if len(req.Databases) == 0 {
		if req.Class == seam.PalaceAccessClassWrite {
			// A write that names no database cannot be checked against any
			// table, so it is refused rather than waved through.
			return g.refuse(log, &PalaceAccessError{FaceID: g.faceID, Family: req.Family, Action: req.Action,
				Class: req.Class, Detail: "the write named no database to check"}, "", "no-database")
		}
		log.Info("palace access decision", "receipt", true, "database", "", "level", "n/a",
			"decision", "allowed", "note", "operation names no database")
		return nil
	}

	var refusal *PalaceAccessError
	for _, database := range req.Databases {
		level := g.snap.access.Level(database)
		if level.Allows(req.Class) {
			log.Info("palace access decision", "receipt", true,
				"database", database, "level", string(level), "decision", "allowed")
			continue
		}
		log.Info("palace access decision", "receipt", true,
			"database", database, "level", string(level), "decision", "refused")
		if refusal == nil {
			refusal = &PalaceAccessError{FaceID: g.faceID, Database: database, Family: req.Family,
				Action: req.Action, Class: req.Class, Level: level}
		}
	}
	if refusal != nil {
		return refusal
	}
	return nil
}

// refuse logs a refusal that has no single database level behind it.
func (g *callGate) refuse(log *slog.Logger, err *PalaceAccessError, database, why string) error {
	log.Info("palace access decision", "receipt", true, "database", database,
		"level", "n/a", "decision", "refused", "cause", why)
	return err
}

// Visible reports whether a database exists from this face's point of view. A
// none database is invisible, not just unreadable.
func (g *callGate) Visible(database string) bool {
	return g.snap.access.Level(database) != seam.PalaceAccessNone
}

var _ seam.PalaceGate = (*callGate)(nil)

// accessSummary renders a table for receipt lines, never for decisions.
func accessSummary(a seam.PalaceFaceAccess) string {
	level := a.Default
	if level == "" {
		level = seam.PalaceAccessRead
	}
	parts := []string{"default=" + string(level)}
	names := make([]string, 0, len(a.Databases))
	for name := range a.Databases {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		parts = append(parts, name+"="+string(a.Databases[name]))
	}
	return strings.Join(parts, ",")
}

// accessEqual compares two tables by what they decide, not by spelling: an
// omitted default is read.
func accessEqual(a, b seam.PalaceFaceAccess) bool {
	return accessSummary(a) == accessSummary(b)
}
