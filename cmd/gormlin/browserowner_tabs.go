package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// The browser lease owns the content-tab family. Releasing it restores every
// surviving tab, including the former active child after an agent creates a tab.
func (b *browserWiring) setNativeTabOwners(ctx context.Context, label string) error {
	if label == "" {
		b.fileGateEpoch.Add(1)
	}
	b.mu.Lock()
	handles := append([]cef.Handle(nil), b.tabOrder...)
	b.mu.Unlock()
	var failures error
	for _, handle := range handles {
		applied, err := b.adapter.host.SetInputOwnerIfLiveContext(ctx, handle, label)
		b.log.Info("browser tab native owner", "module", "browser", "receipt", true,
			"handle", handle, "agent", label != "", "applied", applied, "retired", !applied && err == nil,
			"cause", err)
		if err != nil {
			failures = errors.Join(failures, err)
			if ctx.Err() != nil {
				break
			}
		}
	}
	return failures
}

// Called after registration while the child is hidden, before requested
// navigation or presentation. The supplied guard is checked on the CEF thread.
func (b *browserWiring) inheritTabOwner(ctx context.Context, handle cef.Handle, tabID string) error {
	owner := b.ownerSnapshot()
	label := ""
	if owner.State == "agent" && owner.Owner != nil {
		if tools.ExecutionContextFrom(ctx).OperationID != owner.Owner.OperationID {
			return fmt.Errorf("browser tab owner changed before inheritance")
		}
		label = string(owner.Owner.StandingAgentID)
	} else if owner.State != "human" {
		return fmt.Errorf("browser tab owner transition is not settled")
	}
	applied, err := b.adapter.host.SetInputOwnerIfLiveContext(ctx, handle, label)
	if err == nil && !applied {
		err = fmt.Errorf("browser tab retired before owner inheritance")
	}
	if binding, ok := browserTargetFromContext(ctx); ok && label != "" {
		b.adapter.host.CopyFileNavigationGate(binding.handle, handle)
	}
	b.log.Info("browser tab owner inherited", "module", "browser", "receipt", true,
		"handle", handle, "tab_id", tabID, "owner_revision", owner.Revision,
		"owner_state", owner.State, "applied", applied, "cause", err)
	return err
}

// inheritPageOwner labels a tab no operation asked for (a page-opened tab, the
// restored final tab): the owning agent keeps it, any other state is human.
func (b *browserWiring) inheritPageOwner(ctx context.Context, handle cef.Handle, tabID, source string) error {
	owner := b.ownerSnapshot()
	label := ""
	if owner.State == "agent" && owner.Owner != nil {
		label = string(owner.Owner.StandingAgentID)
	}
	applied, err := b.adapter.host.SetInputOwnerIfLiveContext(ctx, handle, label)
	if err == nil && !applied {
		err = fmt.Errorf("browser tab retired before owner inheritance")
	}
	b.log.Info("browser tab owner inherited", "module", "browser", "receipt", true,
		"handle", handle, "tab_id", tabID, "owner_revision", owner.Revision, "owner_state", owner.State,
		"source", source, "agent", label != "", "applied", applied, "cause", err)
	return err
}
