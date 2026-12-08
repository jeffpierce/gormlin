package main

import "testing"

// A Secure tab's address commits, in either Secure session mode and through a
// sign-in redirect, add nothing to visit history; an ordinary tab's do.
func TestSecureTabAddressCommitsRecordNoHistory(t *testing.T) {
	for _, mode := range []string{secureModeSealed, secureModeIncognito} {
		b := &browserWiring{}
		b.secure.mode = mode
		tab := &browserTabState{ID: "secure-1", Handle: 1, Secure: true}
		for _, address := range []string{"https://portal.example/", "https://login.example/authorize", "https://portal.example/callback?code=c"} {
			tab.pendingHistoryNavigation, tab.pendingHistoryRequest = true, 7
			reason, entry, request := b.recordHistoryAddressLocked(tab, address, nil)
			if reason != "secure_not_recorded" || entry != "" || request != 7 {
				t.Fatalf("%s: %s gave reason %q entry %q request %d", mode, address, reason, entry, request)
			}
		}
		if len(b.history) != 0 || b.historyStatus.Revision != 0 || tab.historyEntryID != "" || tab.lastHistoryAddress != "" {
			t.Fatalf("%s: Secure tab changed history: %+v revision %d", mode, b.history, b.historyStatus.Revision)
		}
	}
	b := &browserWiring{}
	tab := &browserTabState{ID: "plain-1", Handle: 2}
	tab.pendingHistoryNavigation = true
	if reason, entry, _ := b.recordHistoryAddressLocked(tab, "https://portal.example/", nil); reason != "unclassified_visit" || entry == "" || len(b.history) != 1 {
		t.Fatalf("ordinary tab visit not recorded: reason %q entry %q history %+v", reason, entry, b.history)
	}
}
