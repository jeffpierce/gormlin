package main

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// launchPatch is one command-line value (--debug, --log-level) that must reach
// the durable configuration authority once, the same way an Admin edit does.
// A refused or stale-revision attempt is retried by the next start call with a
// fresh expected revision; a committed one is never re-applied.
type launchPatch struct {
	flag    string // flag name, for the error text
	applied bool
	cmd     *seam.ConfigApplyCommand
	patch   func() seam.ConfigPatch
}

// newLaunchPatch is already applied when its flag was not given.
func newLaunchPatch(flag string, given bool, patch func() seam.ConfigPatch) *launchPatch {
	return &launchPatch{flag: flag, applied: !given, patch: patch}
}

func (p *launchPatch) apply(ctx context.Context, authority *config.Authority) error {
	if p.applied {
		return nil
	}
	if p.cmd == nil {
		p.cmd = &seam.ConfigApplyCommand{CommandID: seam.NewOpaqueID(), ExpectedRevision: authority.Current().Revision,
			Source: "cli", Patch: p.patch()}
	}
	receipt, err := authority.ApplyConfig(ctx, *p.cmd)
	if receipt.Outcome == "applied" {
		p.applied = true
	}
	if err != nil {
		return err
	}
	if !p.applied {
		if authority.Current().Revision != p.cmd.ExpectedRevision {
			p.cmd = nil
		}
		return fmt.Errorf("CLI %s configuration: %s", p.flag, receipt.Message)
	}
	return nil
}
