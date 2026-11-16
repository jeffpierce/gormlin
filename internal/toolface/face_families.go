// Gormlin-native; nothing ported.
//
// face_families.go holds the part of a face a families edit replaces in place:
// the registry of mounted families, the policy built for exactly those
// families, and their names. It is one immutable value behind an atomic
// pointer. Every list reads it once and every call pins it once at its start,
// so a call that began before a swap finishes against the families it started
// with, and a call that begins after it sees only the new ones (a tool that left
// is then refused as unknown on this face). No listener is touched and no
// client is disconnected: the tool set is reconciled at once, which tells every
// client holding a listen stream that the list changed.
package toolface

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// familiesSwapReadBound bounds the role read a families swap makes to
// reconcile, so a stalled store cannot hold a configuration edit.
const familiesSwapReadBound = 10 * time.Second

// servedFamilies is what the face serves right now. Never mutated after it is
// published.
type servedFamilies struct {
	registry *tools.Registry
	policy   tools.Policy
	families []string
}

// familiesNow is the served set at this instant; a caller that needs one
// consistent view for a whole request reads it once.
func (s *Server) familiesNow() *servedFamilies { return s.served.Load() }

// SetFamilies replaces the families this face serves without touching its
// listener, then reconciles the advertised tool set, which sends
// tools/list_changed to every client holding a listen stream. The swap itself
// cannot fail. A reconcile that cannot read the role leaves the advertised set
// as it was until the next list, call or watch tick reconciles it, and that
// error is returned so the caller can report it.
func (s *Server) SetFamilies(registry *tools.Registry, policy tools.Policy, families []string) error {
	if policy == nil {
		policy = denyEverything{}
	}
	s.served.Store(&servedFamilies{registry: registry, policy: policy, families: append([]string(nil), families...)})
	ctx, cancel := context.WithTimeout(context.Background(), familiesSwapReadBound)
	defer cancel()
	err := s.reconcileTools(ctx, triggerFamiliesEdit)
	if err != nil {
		s.watch.markStale()
		s.logRoleUnavailable(triggerFamiliesEdit, err)
	}
	return err
}
