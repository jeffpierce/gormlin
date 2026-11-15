//go:build windows || darwin || linux

package cef

import (
	"fmt"
	"sync"
)

// Assets live only in the trusted shell context, never at an external URL.
// Active entries are not evicted behind the UI's back. A bounded-store refusal
// shows the ordinary placeholder; tab replacement/closure releases ownership.
var faviconAssets = struct {
	sync.Mutex
	next   uint64
	images map[string][]byte
}{images: make(map[string][]byte)}

func ReplaceFaviconAsset(previous string, png []byte) string {
	faviconAssets.Lock()
	defer faviconAssets.Unlock()
	delete(faviconAssets.images, previous)
	if len(png) == 0 || len(png) > MaxFaviconImageBytes || len(faviconAssets.images) >= 512 {
		return ""
	}
	faviconAssets.next++
	address := fmt.Sprintf("gormlin://shell/assets/favicon/%d.png", faviconAssets.next)
	faviconAssets.images[address] = append([]byte(nil), png...)
	return address
}

func faviconAsset(address string) ([]byte, string, int) {
	faviconAssets.Lock()
	defer faviconAssets.Unlock()
	if png := faviconAssets.images[address]; png != nil {
		return append([]byte(nil), png...), "image/png", 200
	}
	return shellNotFound, "text/html", 404
}
