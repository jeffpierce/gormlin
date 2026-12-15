package main

import (
	"context"
	"io"
	"log/slog"
	"testing"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPrivateSpawnKeepsTabAccessInsteadOfAdminDefault(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, action := range []string{causeContextMenuLink, causeViewSource, causeSearchSelection} {
		t.Run(action, func(t *testing.T) {
			opener := &browserTabState{ID: "opener", Handle: 1, Private: true, AgentReadable: false}
			tab := &browserTabState{ID: "child", Handle: 2}
			b := &browserWiring{log: log, tabs: map[cef.Handle]*browserTabState{opener.Handle: opener}}
			b.privateAgentsDefault = func() (bool, seam.ConfigRevision) {
				t.Fatal("creation from a Private opener sampled the unrelated Admin default")
				return true, seam.ConfigRevision{}
			}
			opts := tabOptionsFromOpener(opener, action)
			if !opts.private || opts.secure {
				t.Fatalf("opener produced wrong options: %+v", opts)
			}
			if action == causeViewSource {
				// A later change to the opener cannot widen a pending child
				// request that was already issued with Off.
				opener.AgentReadable = true
			}
			b.initializeCreatedPrivateTabLocked(tab, opts.privateOpener)
			if !tab.Private || tab.AgentReadable || b.privateAccessChangedTab != tab.ID {
				t.Fatalf("tab did not inherit Off and invalidate the read projection: private=%t allowed=%t changed=%s", tab.Private, tab.AgentReadable, b.privateAccessChangedTab)
			}
			if _, err := b.privateReadLocked(context.Background(), "browser.read_page", tab); err == nil {
				t.Fatal("browser.read_page admitted the new Private tab")
			}
		})
	}
}

func TestPrivateSpawnWithoutAnExactOpenerDeniesRead(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	opener := &browserTabState{ID: "original", Handle: 1, Private: true, AgentReadable: true}
	b := &browserWiring{log: log, tabs: map[cef.Handle]*browserTabState{opener.Handle: opener}}
	opts := tabOptionsFromOpener(opener, causeViewSource)
	replacement := &browserTabState{ID: "different", Handle: opener.Handle, Private: true, AgentReadable: true}
	b.tabs[opener.Handle] = replacement
	pageChild := &browserTabState{ID: "page-child"}
	b.initializeCreatedPrivateTabLocked(pageChild, opts.privateOpener)
	if !pageChild.Private || pageChild.AgentReadable {
		t.Fatal("page child inherited permission from a replaced opener")
	}
	// Native Private context without a key cannot use a tab at the same
	// numeric handle or fall back to the (readable) unrelated default.
	popupChild := &browserTabState{ID: "popup-child"}
	if source := b.inheritPrivatePopupAccessLocked(popupChild, cef.PopupInfo{OpenerHandle: replacement.Handle}); source != "" || !popupChild.Private || popupChild.AgentReadable {
		t.Fatalf("popup without an exact opener granted access: source=%s private=%t readable=%t", source, popupChild.Private, popupChild.AgentReadable)
	}
}

func TestUnrelatedPrivateTabKeepsAdminDefault(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	b := &browserWiring{log: log, privateAgentsDefault: func() (bool, seam.ConfigRevision) { return true, seam.ConfigRevision{} }}
	independent := &browserTabState{ID: "unrelated"}
	b.initializeCreatedPrivateTabLocked(independent, nil)
	if !independent.Private || !independent.AgentReadable {
		t.Fatal("an unrelated Private tab did not use the Admin default")
	}
}
