package config

import (
	"context"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// securityBaseProblem is why a security patch's SecurityBase refuses it, or "".
// SecurityBase is the section the caller prepared its replacement from; it is
// a comparison, never a change. An agents-tool replacement must carry it, and
// it must still be the live section: a replacement made from an older section
// would silently undo whatever changed since. The guard asks this before it
// raises a card and applyPatch asks it again under the write lock.
func securityBaseProblem(cmd seam.ConfigApplyCommand, live seam.SecurityConfig) string {
	base := cmd.Patch.SecurityBase
	switch {
	case base != nil && cmd.Patch.Security == nil:
		return "A security base is only a comparison for a security replacement; it is not a change by itself."
	case base == nil && cmd.Patch.Security != nil && cmd.Source == "agents-tool":
		return "An agents-tool security change must send the security section it was based on; reload the current security settings and try the change again."
	case base != nil && !securityBaseMatches(*base, live):
		return "The security settings changed after this change was prepared from them (conflict); reload the current security settings and try the change again."
	}
	return ""
}

// securityBaseMatches compares the sections as stored: an empty list equals a
// missing one (JSON omits it), and the folder fields only the host fills in
// are taken from the live rule with the same key, since a caller that read the
// section over the wire may not carry them.
func securityBaseMatches(base, live seam.SecurityConfig) bool {
	b := cloneSecurity(base)
	byKey := make(map[string]seam.PermissionRule, len(live.Permissions))
	for _, rule := range live.Permissions {
		byKey[SecurityRuleKey(rule)] = rule
	}
	for i := range b.Permissions {
		if rule, ok := byKey[SecurityRuleKey(b.Permissions[i])]; ok {
			b.Permissions[i].RealPath, b.Permissions[i].LaterPaths = rule.RealPath, rule.LaterPaths
		}
	}
	return reflect.DeepEqual(b, cloneSecurity(live))
}

type securityRecheckKey struct{}

// WithSecurityRecheck names a check the authority runs after the operator
// approves a guarded security change and before it prepares the change. The
// approval can take as long as the operator likes, so the caller's own grant
// and target are read again once it has returned.
func WithSecurityRecheck(ctx context.Context, check func(context.Context) error) context.Context {
	return context.WithValue(ctx, securityRecheckKey{}, check)
}

func securityRecheck(ctx context.Context) func(context.Context) error {
	check, _ := ctx.Value(securityRecheckKey{}).(func(context.Context) error)
	return check
}
