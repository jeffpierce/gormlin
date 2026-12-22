//go:build cefsitewitness && (linux || windows)

package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
)

// A crash while an agent drives leaves the relay's setting in the profile. The
// next start takes it out before the person's first page.
func TestBrowserSiteStaleRelayWitness(t *testing.T) {
	siteWitnessSeed = func(root string) {
		raw, _ := json.Marshal(map[string]any{"proxy": map[string]string{
			"mode": "fixed_servers", "server": "socks5://127.0.0.1:9", "bypass_list": "<-loopback>"}})
		if err := os.MkdirAll(filepath.Join(root, "content"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "content", "Preferences"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w := newSiteWitness(t, func(*siteWitness, http.ResponseWriter, *http.Request) bool { return false })
	if w == nil {
		return
	}
	mode, err := w.host.ProfileProxy(w.ctx, false)
	if err != nil || mode != cef.ProxySystem {
		t.Errorf("the profile's proxy setting: %d %v", mode, err)
	}
	started := time.Now()
	id, err := w.b.createTabWith(w.ctx, w.allowed+"/plain", false, tabCreateOptions{background: true, pageOwner: true})
	if err != nil {
		t.Fatal(err)
	}
	w.wait("the first page", func() bool { return w.title(id) == "Fixture destination" })
	t.Logf("the first page came after %v", time.Since(started))
}
