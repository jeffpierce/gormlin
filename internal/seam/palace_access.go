// W-native; no quarry provenance.
//
// palace_access.go is the one definition of a Palace face's database access
// and of the gate a family asks before it calls any service method
// (docs/contracts/palace-face-access.md sections 3 and 4).
//
// The gate decides on the RESOLVED typed operation: the family builds the
// request from the same decoded struct its handler executes, so authorization
// and execution can never disagree about which database a call names. The
// face does not re-parse arguments.
package seam

import (
	"context"
	"fmt"
	"strings"
)

// PalaceAccessLevel is one database's access on one face.
type PalaceAccessLevel string

const (
	PalaceAccessNone  PalaceAccessLevel = "none"
	PalaceAccessRead  PalaceAccessLevel = "read"
	PalaceAccessWrite PalaceAccessLevel = "write"
)

// Valid reports whether l is one of the three spellings.
func (l PalaceAccessLevel) Valid() bool {
	return l == PalaceAccessNone || l == PalaceAccessRead || l == PalaceAccessWrite
}

// Allows reports whether this level admits an operation of class c.
func (l PalaceAccessLevel) Allows(c PalaceAccessClass) bool {
	switch c {
	case PalaceAccessClassRead:
		return l == PalaceAccessRead || l == PalaceAccessWrite
	case PalaceAccessClassWrite:
		return l == PalaceAccessWrite
	}
	return false
}

// PalaceFaceAccess is one face's access table. A zero Default means read, so
// an omitted table is never an unscoped face.
type PalaceFaceAccess struct {
	Default   PalaceAccessLevel            `json:"default,omitempty"`
	Databases map[string]PalaceAccessLevel `json:"databases,omitempty"`
}

// Level resolves one database name exactly as given. No trimming and no case
// folding: the family reports the exact name the service will act on.
func (a PalaceFaceAccess) Level(database string) PalaceAccessLevel {
	if level, ok := a.Databases[database]; ok {
		return level
	}
	if a.Default == "" {
		return PalaceAccessRead
	}
	return a.Default
}

// HasNone reports whether any database can resolve to none, which makes the
// hook and palace_backup unservable on this face.
func (a PalaceFaceAccess) HasNone() bool {
	if a.Default == PalaceAccessNone {
		return true
	}
	for _, level := range a.Databases {
		if level == PalaceAccessNone {
			return true
		}
	}
	return false
}

// Validate refuses an unknown level or a blank/padded database name.
func (a PalaceFaceAccess) Validate() error {
	if a.Default != "" && !a.Default.Valid() {
		return fmt.Errorf("tool face access default %q must be read, write or none", a.Default)
	}
	for name, level := range a.Databases {
		if strings.TrimSpace(name) == "" || strings.TrimSpace(name) != name {
			return fmt.Errorf("tool face access names a blank or padded database %q", name)
		}
		if !level.Valid() {
			return fmt.Errorf("tool face access for %q is %q; use read, write or none", name, level)
		}
	}
	return nil
}

// Clone detaches the map.
func (a PalaceFaceAccess) Clone() PalaceFaceAccess {
	if a.Databases == nil {
		return a
	}
	out := PalaceFaceAccess{Default: a.Default, Databases: make(map[string]PalaceAccessLevel, len(a.Databases))}
	for name, level := range a.Databases {
		out.Databases[name] = level
	}
	return out
}

// PalaceAccessClass is what an operation does to the databases it names.
type PalaceAccessClass string

const (
	PalaceAccessClassRead  PalaceAccessClass = "read"
	PalaceAccessClassWrite PalaceAccessClass = "write"
)

// PalaceAccessRequest is one resolved operation, built by the family beside
// its decoder. Databases holds every database the service will touch, as the
// exact values it will use.
type PalaceAccessRequest struct {
	Family    string
	Action    string
	Class     PalaceAccessClass
	Databases []string
}

// CodePalaceAccess is the error code a refusal carries.
const CodePalaceAccess = "ERR-PALACE-ACCESS"

// PalaceGate is what a face puts on the context. In-app dispatch puts none.
type PalaceGate interface {
	// Authorize decides one resolved operation. A non-nil error is the
	// refusal, already worded for the caller and already logged.
	Authorize(ctx context.Context, req PalaceAccessRequest) error
	// Visible reports whether a database exists from this face's point of
	// view. A none database is invisible, not just unreadable.
	Visible(database string) bool
}

type palaceGateKey struct{}

// WithPalaceGate puts a face's gate on ctx.
func WithPalaceGate(ctx context.Context, gate PalaceGate) context.Context {
	return context.WithValue(ctx, palaceGateKey{}, gate)
}

// PalaceGateFrom returns the gate on ctx, or nil for in-app dispatch.
func PalaceGateFrom(ctx context.Context) PalaceGate {
	gate, _ := ctx.Value(palaceGateKey{}).(PalaceGate)
	return gate
}

// AuthorizePalace is the one call every Palace family makes after decoding and
// before calling any service method. With no gate on ctx (in-app dispatch) it
// allows.
func AuthorizePalace(ctx context.Context, req PalaceAccessRequest) error {
	if gate := PalaceGateFrom(ctx); gate != nil {
		return gate.Authorize(ctx, req)
	}
	return nil
}

// PalaceVisible is the read every visibility filter uses: with no gate on ctx
// every database is visible.
func PalaceVisible(ctx context.Context, database string) bool {
	gate := PalaceGateFrom(ctx)
	return gate == nil || gate.Visible(database)
}
