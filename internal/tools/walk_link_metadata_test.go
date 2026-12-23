package tools

import "testing"

func TestShowsLinkRequiresTargetDespiteCachedFolder(t *testing.T) {
	real := t.TempDir()
	w := WalkRules{call: &walkCall{}, shown: map[string]bool{real: true}}
	if w.ShowsLink(real, nil) {
		t.Fatal("cached folder admitted link without target metadata")
	}
}
