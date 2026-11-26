package main

import (
	"context"
	"errors"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (b *browserWiring) configurePrivatePopupPolicy(authority *config.Authority) {
	b.privatePopupConfig = authority
	b.privatePopupsBlocked = authority.BlockPopupsInPrivateTabs
	// The authority and the Browser share the window lifetime. Refresh existing
	// private tabs when a live edit lands, whichever operator surface made it.
	blocked := authority.BlockPopupsInPrivateTabs()
	authority.SubscribeConsumer("browser-private-popup-policy", func(config.Snapshot) error {
		next := b.privatePopupsBlocked()
		if next == blocked {
			return nil
		}
		blocked = next
		b.mu.Lock()
		hasPrivate := false
		for _, tab := range b.tabs {
			hasPrivate = hasPrivate || tab.Private
			if !next {
				tab.privatePopupBlocked = false
			}
		}
		if hasPrivate {
			b.observation.Revision++
		}
		b.mu.Unlock()
		if hasPrivate {
			b.postState()
		}
		return nil
	})
}

func (b *browserWiring) notePrivatePopupBlocked(handle cef.Handle) {
	b.mu.Lock()
	tab := b.tabs[handle]
	if tab == nil || !tab.Private || tab.privatePopupBlocked || b.privatePopupsBlocked == nil || !b.privatePopupsBlocked() {
		b.mu.Unlock()
		return
	}
	tab.privatePopupBlocked = true
	b.observation.Revision++
	b.mu.Unlock()
	b.postState()
}

func (b *browserWiring) controlPrivatePopupPolicy(ctx context.Context, cmd seam.BrowserControlEvent) error {
	if b.privatePopupConfig == nil {
		return errors.New("private popup settings are unavailable")
	}
	b.mu.Lock()
	tab := b.activeTabLocked()
	valid := tab != nil && tab.ID == cmd.TabID && tab.Private
	if valid && cmd.Action == seam.BrowserActionAllowPrivatePopups {
		valid = tab.privatePopupBlocked
	} else if valid {
		valid = privateHomeAddress(tab.URL) && cmd.BlockPopupsInPrivateTabs != nil
	}
	b.mu.Unlock()
	if !valid {
		return errors.New("private tab changed before the popup setting could be saved")
	}

	blocked, source := false, "popup_notice"
	if cmd.Action == seam.BrowserActionSetPrivatePopupBlocking {
		blocked, source = *cmd.BlockPopupsInPrivateTabs, "private_home"
	}
	receipt, err := b.privatePopupConfig.ApplyConfig(ctx, seam.ConfigApplyCommand{
		CommandID: seam.NewOpaqueID(), Source: source, Endpoint: &cmd.Endpoint,
		Patch: seam.ConfigPatch{General: &seam.GeneralPatch{BlockPopupsInPrivateTabs: &blocked}},
	})
	if err != nil {
		return err
	}
	if receipt.Outcome != "applied" {
		return errors.New(receipt.Message)
	}
	return nil
}
