package main

import "context"

// Native close is already a terminal fact. Successor presentation has its own
// retained result and cannot hold the close reconciler or claim a loaded page.
func (b *browserWiring) presentClosedSuccessor(ctx context.Context, s *browserTabRestoreState, source string) {
	err := b.restoreSavedActivation(ctx, s)
	key := s.activation.target
	b.mu.Lock()
	current := b.activeHandle == key.Handle() && b.tabs[key.Handle()] != nil && b.tabs[key.Handle()].Key == key
	visible := b.stageVisible
	if current && err != nil {
		b.stateError = "The surviving page is open, but its presentation failed. Select its tab to retry."
	}
	b.mu.Unlock()
	if err != nil {
		b.log.Warn("browser surviving tab presentation retained", "module", "browser", "receipt", true,
			"source", source, "tab_id", s.activeID, "browser_key", key.String(), "effect", "survivor_not_shown_no_native_close_replay")
	} else if current {
		_ = b.focusNativeTab(ctx, s.host, key.Handle(), s.activeID, source+".active_close_successor", visible)
	}
	b.postState()
}
