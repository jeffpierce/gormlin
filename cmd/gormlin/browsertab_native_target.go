package main

import (
	"fmt"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

// This memory-only guard is repeated at the native effect boundary. Both the
// logical tab and the retained native census must still name this exact child.
func (b *browserWiring) exactTabInputGuard(key cef.BrowserKey, id string) func() error {
	return func() error {
		b.mu.Lock()
		tab := b.tabs[key.Handle()]
		valid := key.Valid() && tab != nil && tab.Key == key && tab.ID == id && b.activeHandle == key.Handle()
		var host *cef.Host
		if b.adapter != nil {
			host = b.adapter.host
		}
		b.mu.Unlock()
		if !valid || host == nil {
			return fmt.Errorf("native tab target superseded")
		}
		actual, ok := host.BrowserKey(key.Handle())
		if !ok || actual != key {
			return fmt.Errorf("native tab identity retired or replaced")
		}
		return nil
	}
}
