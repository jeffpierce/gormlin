package main

import (
	"errors"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

var errInitialTabIntentSuperseded = errors.New("initial tab navigation intent superseded")

// Registration precedes the first requested GET. Keep its accepted replay
// intent until a real nonblank address arrives, without calling it observed.
func (b *browserWiring) acceptInitialTabNavigation(key cef.BrowserKey, url string) {
	b.mu.Lock()
	if tab := b.tabs[key.Handle()]; tab != nil && tab.Key == key && !tab.initialReplayCanceled && tab.initialReplayURL == "" {
		tab.initialReplayURL, tab.initialReplayAccepted = url, true
	}
	b.mu.Unlock()
}

func (b *browserWiring) initialTabNavigationGuard(key cef.BrowserKey) func() error {
	return func() error {
		b.mu.Lock()
		defer b.mu.Unlock()
		tab := b.tabs[key.Handle()]
		if tab == nil || tab.Key != key || tab.initialReplayCanceled {
			return errInitialTabIntentSuperseded
		}
		return nil
	}
}

func (b *browserWiring) supersedeInitialTabNavigation(handle cef.Handle) {
	b.mu.Lock()
	if tab := b.tabs[handle]; tab != nil {
		tab.initialReplayAccepted = false
		tab.initialReplayCanceled = true
	}
	b.mu.Unlock()
}
